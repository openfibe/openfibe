package chat

import (
	"context"
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/scheduler"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/timing"
)

// SwarmEngine — fibe do и fibe select для прогонов диалога (run.Engine с журналом);
// собирает композиционный корень приложения.
type SwarmEngine interface {
	DoTask(ctx context.Context, spec run.DoSpec) (*run.RunReport, error)
	SelectTask(ctx context.Context, spec run.SelectSpec) (*run.RunReport, error)
	// TryToolchain — проба предложенного набора на базе прогона (swarm-unknown-toolchain).
	TryToolchain(ctx context.Context, spec run.TrySpec) (run.TryResult, error)
}

// errSwarmStopped — прогон остановил пользователь.
var errSwarmStopped = errors.New("the swarm run was stopped by the user")

// RunProgress — ход идущего прогона; живёт в памяти, пока прогон идёт.
type RunProgress struct {
	Generation []scheduler.Sample `json:",omitempty"`
	Timing     *timing.Summary    `json:",omitempty"`
	Run        int64
	// Steps — события шагов по порядку: stage_start, candidate_*, task_done.
	Steps []run.Event
	// Agents — последний agent_progress каждого агента (роль и номер).
	Agents []run.Event
}

// swarmJob — идущий прогон приложения.
type swarmJob struct {
	project      string
	commands     *executor.Queue
	finished     bool
	preparing    bool
	ctx          context.Context
	notes        runNotes
	pendingNotes sync.WaitGroup
	session      string
	run          int64
	cancel       context.CancelCauseFunc
	progress     RunProgress
}

// SwarmRunning сообщает, идёт ли прогон: перед закрытием приложение предупреждает.
func (s *Service) SwarmRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range s.swarms {
		if job == nil || !job.finished {
			return true
		}
	}
	return false
}

// kick запускает разбор очереди прогонов, если он не идёт.
func (s *Service) kick() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.working {
		return
	}
	s.working = true
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			r, ok := s.nextRun()
			if !ok {
				return
			}
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer func() {
					s.mu.Lock()
					delete(s.swarms, r.SessionID)
					s.mu.Unlock()
					s.kick()
				}()
				s.execRun(r)
			}()
		}
	}()
}

// nextRun — самый ранний подтверждённый прогон; нет его — разбор кончается.
// Очередь читается под s.mu: подтверждение, пришедшее после пустого ответа,
// застанет working = false и запустит разбор снова.
func (s *Service) nextRun() (history.Run, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		s.working = false
		return history.Run{}, false
	}
	queued, err := s.opts.Store.QueuedRuns(context.Background())
	if err != nil || len(queued) == 0 {
		s.working = false
		return history.Run{}, false
	}
	for _, r := range queued {
		if _, busy := s.swarms[r.SessionID]; !busy {
			runCtx, cancel := context.WithCancelCause(s.base)
			s.swarms[r.SessionID] = &swarmJob{session: r.SessionID, run: r.ID, ctx: runCtx, cancel: cancel, preparing: true, progress: RunProgress{Run: r.ID}}
			return r, true
		}
	}
	s.working = false
	return history.Run{}, false
}

// execRun ведёт один прогон очереди до конца. Прогон с предложенным набором начинается
// с пробы под тем же резервом: остановка, закрытие приложения и удаление диалога действуют на неё.
func (s *Service) execRun(queued history.Run) {
	ctx := context.Background()
	s.mu.Lock()
	job := s.swarms[queued.SessionID]
	s.mu.Unlock()
	runCtx := job.ctx
	defer job.cancel(nil)
	d, err := s.lock(ctx, queued.SessionID)
	if err != nil {
		return
	}

	tried := len(queued.Toolchain) > 0
	if tried {
		if !s.tryToolchain(ctx, runCtx, d, job, queued) {
			return
		}
		if d, err = s.lock(ctx, queued.SessionID); err != nil {
			return
		}
	}
	r, spec, sel, err := s.prepareRun(runCtx, d, queued.ID, job)
	if err != nil || r.State != history.RunRunning {
		s.finishPreparation(d, job)
		s.wakeFollow(d)
		d.mu.Unlock()
		return
	}
	s.mu.Lock()
	job.preparing = false
	s.mu.Unlock()
	d.mu.Unlock()

	runCtx = executor.WithProjectQueue(runCtx, job.commands)
	emit := s.onRunEvent(d, job)
	runCtx, session := s.pool.Start(runCtx, fmt.Sprint(queued.ID), func(v scheduler.Sample) {
		emit(run.Event{Kind: "generation", Generation: &v, Time: v.Time, TaskID: r.TaskID})
	})
	var rep *run.RunReport
	if sel != nil {
		sel.OnEvent = s.onRunEvent(d, job)
		rep, err = s.opts.Swarm.SelectTask(runCtx, *sel)
	} else {
		spec.OnEvent = s.onRunEvent(d, job)
		spec.OnTiming = func(snapshot *timing.Summary) {
			spec.OnEvent(run.Event{Kind: "timing", Timing: snapshot, Time: time.Now(), TaskID: spec.TaskID})
		}
		rep, err = s.opts.Swarm.DoTask(runCtx, spec)
	}

	session.Close()
	if rep != nil && sel == nil {
		rep.Generation = session.History()
	}
	job.pendingNotes.Wait()
	s.mu.Lock()

	paid := job.progress.paid()
	s.mu.Unlock()
	d.mu.Lock()
	r, saveErr := s.endRun(ctx, d, r.ID, rep, paid, err, context.Cause(runCtx))
	s.mu.Lock()
	job.finished = true
	s.mu.Unlock()
	if saveErr == nil {
		s.emitUsage(d)
	}
	d.mu.Unlock()
	if saveErr != nil || errors.Is(context.Cause(runCtx), ErrClosed) {
		// Итог не записан или приложение закрывается: оркестратор узнает его со
		// следующим ходом (Noted остался false).
		return
	}
	s.deliver(ctx, r)
}

// prepareRun переводит подтверждённый прогон в running и собирает его запуск;
// d.mu взят. Прогон, у которого сменился HEAD, снова ждёт подтверждения.
func (s *Service) prepareRun(ctx context.Context, d *dialog, id int64, job *swarmJob) (history.Run, run.DoSpec, *run.SelectSpec, error) {
	r, err := s.opts.Store.GetRun(ctx, d.id, id)
	if err != nil || r.State != history.RunQueued {
		return r, run.DoSpec{}, nil, err
	}
	x, err := s.opts.Store.Session(ctx, d.id)
	if err != nil {
		return r, run.DoSpec{}, nil, err
	}
	fail := func(err error) (history.Run, run.DoSpec, *run.SelectSpec, error) {
		r.State, r.Error, r.EndedAt = history.RunFailed, err.Error(), time.Now().UTC()
		return r, run.DoSpec{}, nil, errors.Join(err, s.saveRun(ctx, d, r))
	}
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return fail(fmt.Errorf("load config: %w", err))
	}
	project := x.Repo
	s.assignCommands(job, project)
	x, err = s.execution(ctx, d.id, id, 0)
	if err != nil {
		return fail(err)
	}
	reselect := r.TaskID != ""
	// Песочница — до начала прогона: не собрать её — прогон не начинается.
	var sbx sandbox.Env
	app, err := s.app()
	if err != nil && !reselect {
		return fail(err) // включена ли песочница, неизвестно
	}
	if !reselect && app.SwarmSandbox {
		if s.opts.Sandbox == nil {
			return fail(errors.New("the swarm sandbox is not available in this build"))
		}
		if sbx, err = s.opts.Sandbox(ctx, cfg); err != nil {
			return fail(err)
		}
	}
	if !reselect {
		if f := d.follow; f.Enabled() && f.RunID == id {
			mode, e := cfg.Mode(r.Slider)
			if e != nil {
				return fail(e)
			}
			if mode.MaxPaidCalls > f.Reservations[id] {
				return fail(errors.New("swarm cost ceiling changed, review the paid limit"))
			}
		}
		head, dirty, err := projectBase(ctx, x.Repo)
		if err != nil {
			return fail(err)
		}
		if head != r.Base {
			r.State, r.QueuedAt, r.Base, r.Dirty = history.RunProposed, time.Time{}, head, dirty
			r.Error = ErrBaseMoved.Error()
			return r, run.DoSpec{}, nil, s.saveRun(ctx, d, r)
		}
		tree, e := s.opts.Store.Tree(ctx, d.id)
		if e != nil {
			return fail(e)
		}
		r.GitDir = tree.GitDir
		r.TaskID = fmt.Sprintf("t-%s-r%d", time.Now().Format("20060102-150405"), r.ID)
		r.RunDir = filepath.Join(x.Repo, ".fibe", "runs", r.TaskID)
	}
	var limit *run.SelectLimit
	if reselect && r.RecoveryGate != "" {
		limit, err = judgeLimit(r)
		if err != nil {
			return fail(err)
		}
		if reserve, ok := d.follow.Reservations[id]; ok && limit.Reserved != reserve {
			return fail(errors.New("judge reservation changed"))
		}
	}
	if err := s.guardSpecRun(ctx, d.id, r.ID, true); err != nil {
		return fail(err)
	}
	r.State, r.StartedAt, r.EndedAt, r.Error = history.RunRunning, time.Now().UTC(), time.Time{}, ""
	if !reselect {
		// Новый прогон начинается с нулевого счёта; повтору судьи поле не принадлежит
		// (gui-agents-panel-history, design §3).
		r.Usage = &history.RunUsage{}
	}
	if err := s.saveRun(ctx, d, r); err != nil {
		return r, run.DoSpec{}, nil, err
	}
	agentTimeout := time.Duration(cfg.AgentTimeoutMin) * time.Minute
	if reselect {
		return r, run.DoSpec{}, &run.SelectSpec{Limit: limit, AgentTimeout: agentTimeout, RepoRoot: x.Repo, TaskID: r.TaskID, Config: cfg}, nil
	}
	spec := run.DoSpec{ReserveModel: &r.ReserveModel, PlanSpec: run.PlanSpec{AgentTimeout: agentTimeout, TaskID: r.TaskID, RepoRoot: x.Repo, Request: r.Task, BaseRef: r.Base,
		Slider: run.Slider(r.Slider), Config: cfg}, Sandbox: sbx}
	if s.opts.SwarmHistory != nil {
		spec.History = s.opts.SwarmHistory(project, cfg)
	}
	if s.opts.SkillRoots != nil {
		spec.SkillRoots = s.opts.SkillRoots(x.Repo)
	}
	return r, spec, nil, nil
}

// onRunEvent переносит события прогона в поток диалога. Событие run_usage счёт
// в базу пишет и в Steps не кладёт (карточке он не нужен), но в поток пересылает.
func (s *Service) onRunEvent(d *dialog, job *swarmJob) func(run.Event) {
	return func(ev run.Event) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if text := job.notes.observe(ev); text != "" && !d.deleted {
			job.pendingNotes.Add(1)
			go func() { defer job.pendingNotes.Done(); s.progressNote(job, text) }()
		}
		if ev.Kind == run.EventRunUsage {
			if err := s.saveRunUsage(d, job.run, ev.Usage, ev.UsageDetail); err != nil {
				s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("save run usage: %v", err)})
			}
			if !d.deleted {
				s.emit(d, Event{Kind: EventRunProgress, RunID: job.run, RunEvent: &ev})
				s.emitUsage(d)
			}
			return
		}
		s.mu.Lock()
		p := &job.progress
		if ev.Generation != nil {
			values := slices.Clone(p.Generation)
			i := slices.IndexFunc(values, func(v scheduler.Sample) bool { return v.Stand == ev.Generation.Stand })
			if i < 0 {
				values = append(values, *ev.Generation)
			} else {
				values[i] = *ev.Generation
			}
			p.Generation = values
		} else if ev.Timing != nil {
			p.Timing = ev.Timing
		} else if ev.Kind == run.EventAgentProgress {
			i := slices.IndexFunc(p.Agents, func(a run.Event) bool { return a.Role == ev.Role && a.Index == ev.Index })
			if i < 0 {
				p.Agents = append(p.Agents, ev)
			} else {
				p.Agents[i] = ev
			}
		} else {
			p.Steps = append(p.Steps, ev)
		}
		s.mu.Unlock()
		if !d.deleted {
			s.emit(d, Event{Kind: EventRunProgress, RunID: job.run, RunEvent: &ev})
		}
	}
}

// saveRunUsage пишет счёт прогона в базу от свежего GetRun, чтобы endRun и
// recoverRuns не затёрли потраченное; сбой записи прогон не останавливает.
// d.mu взят.
func (s *Service) saveRunUsage(d *dialog, id int64, u run.Usage, detail *run.UsageDetail) error {
	ctx, cancel := context.WithTimeout(context.Background(), journalWriteTimeout)
	defer cancel()
	r, err := s.opts.Store.GetRun(ctx, d.id, id)
	if err != nil {
		return err
	}
	if r.Usage != nil && detail != nil && detail.Version < r.Usage.Version {
		return nil
	}
	r.Usage = &history.RunUsage{Paid: history.Spend(u.Paid), Free: history.Spend(u.Free)}
	var rows []history.AttemptRecord
	if detail != nil {
		r.Usage.Version = detail.Version
		for _, rec := range detail.Records {
			row, err := attemptRow(rec)
			if err != nil {
				return err
			}
			rows = append(rows, row)
		}
	}
	return s.opts.Store.UpdateRunUsage(ctx, r, rows)
}

// progress — копия хода идущего прогона диалога id; nil — у диалога прогон не идёт.
func (s *Service) progress(id string) *RunProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.swarms[id] == nil || s.swarms[id].finished {
		return nil
	}
	p := s.swarms[id].progress
	p.Steps, p.Agents = slices.Clone(p.Steps), slices.Clone(p.Agents)
	return &p
}

// paid — платные вызовы по последнему событию paid_call; 0 — событий не было.
func (p *RunProgress) paid() int {
	for i := len(p.Steps) - 1; i >= 0; i-- {
		if p.Steps[i].Kind == run.EventPaidCall {
			return p.Steps[i].PaidCalls
		}
	}
	return 0
}

// endRun записывает итог прогона; d.mu взят. Статус берётся только из отчёта;
// без отчёта платные вызовы — paid, из событий прогона.
func (s *Service) endRun(ctx context.Context, d *dialog, id int64, rep *run.RunReport, paid int, runErr, cause error) (history.Run, error) {
	if rep != nil && rep.Usage != nil && rep.UsageDetail != nil {
		// Сбой записи расхода виден notice, итог прогона пишется всё равно.
		if err := s.saveRunUsage(d, id, *rep.Usage, rep.UsageDetail); err != nil {
			s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("save run usage: %v", err)})
		}
	}
	r, err := s.opts.Store.GetRun(ctx, d.id, id)
	if err != nil {
		return r, err
	}
	reselected := r.Status == string(run.StatusJudgeUnavailable)
	r.EndedAt, r.Error = time.Now().UTC(), ""
	if rep == nil {
		// Повтор выбора судьи, сорвавшийся до вызовов, прежних вызовов не стирает.
		r.PaidCalls = max(r.PaidCalls, paid)
	} else {
		r.Status, r.PaidCalls = string(rep.Status), rep.PaidCalls+rep.PlanPaidCalls
		if rep.UsageError != "" {
			s.emit(d, Event{Kind: EventNotice, Notice: "save run usage: " + rep.UsageError})
		}
		if rep.RunDir != "" {
			r.RunDir = rep.RunDir
		}
		if rep.Status == run.StatusJudgeUnavailable && rep.JudgeUnavailable != "" {
			r.Error = rep.JudgeUnavailable
		}
		if r.Error == "" && rep.BaseCheckOutput != "" && !goodOrInterrupted(rep.Status) {
			r.Error = baseCheckFailed + rep.BaseCheckOutput
		}
		if r.Error == "" {
			r.Error = rep.Error
		}
	}
	r.ExecutionError = runErr != nil
	if rep != nil && ready(rep) && rep.Branch == "fibe/"+r.TaskID && rep.BranchSHA != "" {
		r.ResultBranch = "refs/heads/" + rep.Branch
		r.ResultSHA = rep.BranchSHA
	}
	if rep != nil && !reselected && (rep.Status == run.StatusNeedsHuman || rep.Status == run.StatusJudgeUnavailable) && d.follow.Enabled() && d.follow.RunID == r.ID {
		ceiling := d.follow.Reservations[id]
		if rep.MaxPaidCalls > 0 && rep.PlanPaidCalls >= 0 && rep.MaxPaidCalls <= ceiling-rep.PlanPaidCalls {
			ceiling = rep.PlanPaidCalls + rep.MaxPaidCalls
		}
		r.RecoveryGate = encodeGate(rep, ceiling)
	}
	if rep != nil && rep.Status == run.StatusNeedsHuman && d.follow.Enabled() && d.follow.RunID == r.ID {
		if rep.TaskID != r.TaskID || rep.BaseSHA != r.Base {
			r.ExecutionError = true
			if runErr == nil {
				r.Error = "run report does not match the task or base commit"
			}
		}
	}
	if runErr != nil {
		r.Error = runErr.Error()
	}
	// Отчёт знает только «context canceled»: кто остановил прогон, знает причина отмены.
	// Содержательная ошибка движка остаётся как есть.
	if cause != nil && !ready(rep) && (runErr == nil || errors.Is(runErr, context.Canceled)) {
		r.Error = "run interrupted: " + cause.Error()
	}
	switch {
	case cause != nil && !ready(rep):
		r.State = history.RunInterrupted
	case rep != nil && rep.RepairTimedOut:
		r.State, r.Error = history.RunFailed, rep.RepairError
	case rep == nil && runErr != nil:
		r.State = history.RunFailed
	default:
		r.State = history.RunFinished
	}
	if ready(rep) {
		authorFamily := func(f string) string {
			if rep.Stand != nil && rep.Stand.FamilyInferred && strings.EqualFold(f, rep.Stand.Family) {
				return ""
			}
			return f
		}
		families := []string{authorFamily(rep.AuthorFamily)}
		if rep.TestAuthor != nil {
			found := false
			for _, a := range rep.TestAuthor.Attempts {
				if a.Accepted {
					families = append(families, authorFamily(a.Family))
					found = true
				}
			}
			if !found && len(rep.TestAuthor.Files) > 0 {
				families = append(families, "")
			}
		}
		if err := s.opts.Store.SaveRunAuthors(ctx, d.id, id, families); err != nil {
			return r, err
		}
	}
	r.Noted = false
	return r, s.saveRun(ctx, d, r)
}

// baseCheckFailed — причина итога, когда гейт падал на базе до роя (спека
// gate-verification «Вывод проверки на красной базе»).
const baseCheckFailed = "the project check already failed on the base commit before the swarm, the failures may not be related to the task; check output on the base:\n"

// ready — ветка собрана: остановка застала прогон уже на ревью, и результат его
// годен (chat-swarm «Остановка во время ревью»).
func ready(rep *run.RunReport) bool {
	return rep != nil && (rep.Status == run.StatusReadyForReview || rep.Status == run.StatusReadyForReviewUnjudged)
}

// goodOrInterrupted — статус с годным кандидатом, ожидающий судью или прерванный.
func goodOrInterrupted(st run.Status) bool {
	switch st {
	case run.StatusReadyForReview, run.StatusReadyForReviewUnjudged, run.StatusJudgeUnavailable, run.StatusInterrupted:
		return true
	}
	return false
}

// Платную модель будит только итог прогона с карточкой оркестратора.
func (s *Service) deliver(ctx context.Context, r history.Run) {
	if d, e := s.lock(ctx, r.SessionID); e == nil {
		enabled := d.follow.Enabled()
		if enabled {
			s.wakeFollow(d)
		}
		d.mu.Unlock()
		if enabled {
			return
		}
	}
	x, err := s.opts.Store.Session(ctx, r.SessionID)
	if err != nil {
		return
	}
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return
	}
	if p, ok := cfg.Profiles[x.Model]; !ok || (!r.FromModel && p.Lane == config.LanePaid) {
		return
	}
	d, err := s.lock(ctx, r.SessionID)
	if err != nil {
		return
	}
	r, ok := s.setNoted(ctx, d, r.ID, true)
	d.mu.Unlock()
	if !ok {
		return
	}
	if err := s.begin(ctx, r.SessionID, &Queued{Source: "swarm", Text: resultText(r)}); err != nil {
		if d, lErr := s.lock(ctx, r.SessionID); lErr == nil {
			if _, ok := s.setNoted(ctx, d, r.ID, false); ok { // не ушло — уйдёт со следующим ходом
				s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("the result of swarm run %d will go to the model with the next message: %v", r.ID, err)})
			}
			d.mu.Unlock()
		}
	}
}

// setNoted меняет отметку «итог передан» у прогона, перечитав его: прогон, вернувшийся
// на карточку после пробы, пользователь правит и решает, пока итог уходит модели.
// false — сообщать больше нечего: отметка уже такая, прогон ушёл дальше или не записан;
// d.mu взят.
func (s *Service) setNoted(ctx context.Context, d *dialog, id int64, noted bool) (history.Run, bool) {
	r, err := s.opts.Store.GetRun(ctx, d.id, id)
	if err != nil || r.Noted == noted || !(ended(r.State) || trialFailedRun(r)) {
		return r, false
	}
	r.Noted = noted
	return r, s.saveRun(ctx, d, r) == nil
}

func ptr[T any](v T) *T { return &v }

// swarmNote — итоги прогонов, ещё не переданные оркестратору; d.mu взят.
func (s *Service) swarmNote(ctx context.Context, d *dialog) (string, []history.Run, error) {
	runs, err := s.opts.Store.Runs(ctx, d.id)
	if err != nil {
		return "", nil, err
	}
	var parts []string
	var due []history.Run
	for _, r := range runs {
		if r.Noted || !(ended(r.State) || trialFailedRun(r)) {
			continue
		}
		if d.follow.Recovery != nil && r.ID == d.follow.Recovery.RunID {
			continue
		}
		text := resultText(r)
		if f := d.follow; f.Enabled() && r.ID == f.RunID && winner(r) {
			text = fmt.Sprintf("Swarm run %d finished with status %s. Task: %q. Paid calls: %d. Use apply_swarm for this task when active.", r.ID, r.Status, r.Task, r.PaidCalls)
		}
		parts = append(parts, text)
		due = append(due, r)
	}
	return strings.Join(parts, "\n\n"), due, nil
}

func ended(st history.RunState) bool {
	return st == history.RunFinished || st == history.RunFailed || st == history.RunInterrupted
}

// resultText — итог прогона для модели.
func resultText(r history.Run) string {
	if trialFailedRun(r) {
		return trialText(r)
	}
	var b strings.Builder
	switch r.State {
	case history.RunFailed:
		fmt.Fprintf(&b, "Swarm run %d failed", r.ID)
		if r.Status == "" {
			b.WriteString(" before a report")
		}
	case history.RunInterrupted:
		fmt.Fprintf(&b, "Swarm run %d was interrupted", r.ID)
	default:
		fmt.Fprintf(&b, "Swarm run %d finished", r.ID)
	}
	if r.Status != "" {
		fmt.Fprintf(&b, " with status %s", r.Status)
	}
	fmt.Fprintf(&b, ". Task: %q. Paid calls: %d.", r.Task, r.PaidCalls)
	if r.Error != "" {
		fmt.Fprintf(&b, " Reason: %s.", r.Error)
	}
	if r.Status == string(run.StatusReadyForReview) || r.Status == string(run.StatusReadyForReviewUnjudged) {
		fmt.Fprintf(&b, " The result is on branch fibe/%s; it is not applied to the working copy, the user applies it from the run card.", r.TaskID)
	}
	if r.RunDir != "" {
		fmt.Fprintf(&b, " Run directory: %s.", r.RunDir)
	}
	return b.String()
}

// StopSwarm останавливает прогон: идущий кончается со статусом INTERRUPTED,
// ждущий в очереди — не начинается.
func (s *Service) StopSwarm(ctx context.Context, id string, runID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	job := s.swarms[id]
	preparing := job != nil && job.run == runID && job.preparing
	if preparing {
		job.cancel(errSwarmStopped)
	}
	s.mu.Unlock()
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if preparing {
		r, err := s.opts.Store.GetRun(ctx, id, runID)
		if err != nil {
			return err
		}
		if r.State == history.RunInterrupted || r.State == history.RunProposed {
			if d.follow.RunID == runID && d.follow.State == "active" {
				return s.pauseFollow(d, "stopped", "swarm stopped by the user")
			}
			return nil
		}
	}
	return s.stopRunLocked(ctx, d, runID)
}
func (s *Service) stopRunLocked(ctx context.Context, d *dialog, runID int64) error {
	r, err := s.opts.Store.GetRun(ctx, d.id, runID)
	if err != nil {
		return err
	}
	if d.follow.RunID == runID && (r.State == history.RunQueued || r.State == history.RunTrying || r.State == history.RunRunning) {
		if err = s.pauseFollow(d, "stopped", "swarm stopped by the user"); err != nil {
			return err
		}
	}
	switch r.State {
	case history.RunQueued:
		r.State, r.EndedAt = history.RunInterrupted, time.Now().UTC()
		return s.saveRun(ctx, d, r)
	case history.RunRunning, history.RunTrying:
		s.mu.Lock()
		if job := s.swarms[d.id]; job != nil && job.run == runID {
			job.cancel(errSwarmStopped)
		}
		s.mu.Unlock()
		return nil
	}
	return fmt.Errorf("swarm run %d is %s, there is nothing to stop", runID, r.State)
}

// ReselectSwarm повторяет выбор судьи прогона JUDGE_UNAVAILABLE по правилам
// fibe select: платный вызов, в общей очереди прогонов.
func (s *Service) ReselectSwarm(ctx context.Context, id string, runID int64) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	r, err := s.opts.Store.GetRun(ctx, id, runID)
	if err == nil && (r.State != history.RunFinished || r.Status != string(run.StatusJudgeUnavailable)) {
		err = fmt.Errorf("swarm run %d is not waiting for a judge (status %q)", runID, r.Status)
	}
	if err == nil {
		r.State, r.QueuedAt = history.RunQueued, time.Now().UTC()
		err = s.saveRun(ctx, d, r)
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	s.kick()
	return nil
}

// stopSwarmOf прерывает идущий прогон удаляемого диалога.
func (s *Service) stopSwarmOf(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if job := s.swarms[id]; job != nil {
		job.cancel(errSwarmStopped)
	}
}

var _ SwarmEngine = (*run.Engine)(nil)

// Отменённая подготовка не должна повторно попасть в разбор очереди.
// При выходе приложения подтверждение восстановит recoverRuns.
func (s *Service) finishPreparation(d *dialog, job *swarmJob) {
	if !errors.Is(context.Cause(job.ctx), errSwarmStopped) {
		return
	}
	ctx := context.Background()
	r, err := s.opts.Store.GetRun(ctx, d.id, job.run)
	if err == nil && r.State == history.RunQueued {
		err = s.stopRunLocked(ctx, d, job.run)
	}
	if err != nil {
		s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("stop preparation: %v", err)})
	}
}

func (s *Service) assignCommands(job *swarmJob, project string) {
	s.mu.Lock()
	if job.commands != nil {
		s.mu.Unlock()
		return
	}
	job.project = project
	job.commands = &executor.Queue{}
	for _, other := range s.swarms {
		if other != job && other.project == project && other.commands != nil {
			job.commands = other.commands
			break
		}
	}
	s.mu.Unlock()
}
