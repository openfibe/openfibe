package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// Положения переключателя роя — режимы fibe do (spec chat-swarm).
var sliders = []string{config.ModeCheap, config.ModeBalanced, config.ModeQuality}

// ErrBaseMoved — HEAD проекта сменился после предложения прогона: база
// прогона обновлена, и он снова ждёт подтверждения.
var ErrBaseMoved = errors.New("the project HEAD has changed since the swarm run was proposed; check the new base commit and confirm again")

// SwarmCard — содержимое карточки history.PendingSwarm.
type SwarmCard struct {
	ToolUseID string `json:"tool_use_id"`
	Run       int64  `json:"run"`
}

// SwarmState — переключатель и прогоны диалога.
type SwarmState struct {
	TestAuthors  map[string]string `json:",omitempty"`
	ReserveLanes map[string]string `json:",omitempty"`
	Slider       string
	// Ceilings — потолок платных вызовов прогона в каждом положении (вместе с планировщиком).
	Ceilings map[string]int
	// Unavailable — почему рой не запустить кнопкой; "" — можно. В проекте без набора
	// причина остаётся, хотя оркестратор может предложить рой вместе с набором.
	Unavailable string
	// Needs — чего из git не хватает рою: причина — Unavailable.
	Needs SwarmNeed `json:",omitempty"`
	Runs  []history.Run
	// Proposals — данные карточек прогонов с предложенным набором (proposed, trying) по номеру прогона.
	Proposals map[int64]SwarmProposal
	// Progress — ход идущего прогона диалога; nil — у диалога прогон не идёт.
	Progress *RunProgress
}

const swarmDescription = "Hand a coding task to the swarm: several local candidates solve it in parallel from the last commit, " +
	"a gate and a judge pick the winner, and the result lands on a branch. Use it for a self-contained " +
	"change of behavior that a test can check. In the task describe the behavior with examples of input and result: " +
	"a separate agent writes the tests from it before the candidates start, and the existing tests are frozen, " +
	"so do not ask to write or change tests, do not say where or how to write them and do not name the commands that check the result." +
	" The run itself goes in the background and its result comes in a later message."

var startSwarmSpec = tools.Spec{
	Name:        "start_swarm",
	Description: swarmDescription + " The run is queued immediately without user confirmation. A change of HEAD or an app restart before it starts requires confirmation.",
	InputSchema: json.RawMessage(`{"type":"object","properties":{` +
		`"task":{"type":"string","description":"the task for the swarm, complete and self-contained: the swarm does not see this chat"},` +
		`"reason":{"type":"string","description":"why the swarm suits this task better than doing it here"}},"required":["task"]}`),
}

// swarmUnavailable — почему рой не запустить кнопкой в проекте repo; "" — можно.
// propose — набора у проекта нет, и оркестратор может предложить рой вместе с набором
// (swarm-unknown-toolchain): тогда причина кнопки остаётся.
func (s *Service) swarmUnavailable(ctx context.Context, repo string) (why string, propose bool) {
	if s.opts.Swarm == nil {
		return "the swarm is not set up in this app", false
	}
	need, needWhy := swarmNeed(ctx, repo)
	if need == NeedGit {
		return needWhy, false
	}
	cfg, err := s.swarmConfig(repo)
	if err == nil && needWhy != "" {
		// До создания репозитория: в нём неотслеживаемый .fibe/profiles.yaml считается своим.
		err = run.CheckRepoTrust(ctx, cfg)
	}
	if err != nil {
		return "the swarm is not available: " + err.Error(), false
	}
	if needWhy != "" {
		return needWhy, false
	}
	// Рой доступен по набору инструментов проекта (swarm-any-language): причина
	// отказа — из определения набора, она называет ключ toolchain.
	// Несколько подпроектов — рой доступен: подпроект выбирает планировщик
	// (swarm-subprojects).
	var pe *toolchain.ProjectsError
	_, err = toolchain.Resolve(ctx, repo, cfg)
	if err == nil || errors.As(err, &pe) {
		return "", false
	}
	why = "the swarm is not available: " + err.Error() + " (or in the project settings)"
	if !errors.Is(err, toolchain.ErrNoToolchain) || s.opts.SaveToolchain == nil {
		return why, false
	}
	// Набор сохраняется в .fibe/profiles.yaml; файл команды, отслеживаемый git, приложение не правит.
	tracked, terr := gitx.NewRepo(repo).TracksFibeConfig(ctx)
	switch {
	case terr != nil:
		return "the swarm is not available: " + terr.Error(), false
	case tracked:
		return "the swarm is not available: .fibe/profiles.yaml is tracked by git and the app does not edit it; set the toolchain key in it by hand", false
	}
	return why, true
}

// swarmConfig — настройки проекта для роя; nil — источника настроек нет.
func (s *Service) swarmConfig(repo string) (*config.Config, error) {
	if s.opts.Config == nil {
		return nil, nil
	}
	cfg, err := s.opts.Config(repo)
	if err != nil {
		return nil, fmt.Errorf("read the config: %w", err)
	}
	return cfg, nil
}

// projectBase — HEAD проекта и незакоммиченные файлы (пути от корня репозитория).
func projectBase(ctx context.Context, repo string) (head string, dirty []string, err error) {
	res, err := gitx.Run(ctx, repo, gitx.WorktreeEnv(), nil, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || res.ExitCode != 0 {
		return "", nil, errors.Join(err, fmt.Errorf("read the project HEAD: %s", strings.TrimSpace(string(res.Stderr))))
	}
	head = strings.TrimSpace(string(res.Stdout))
	res, err = gitx.Run(ctx, repo, gitx.WorktreeEnv(), nil, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil || res.ExitCode != 0 {
		return "", nil, errors.Join(err, fmt.Errorf("read uncommitted changes: %s", strings.TrimSpace(string(res.Stderr))))
	}
	dirty = []string{}
	entries := strings.Split(string(res.Stdout), "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		dirty = append(dirty, e[3:])
		if e[0] == 'R' || e[0] == 'C' {
			i++ // за переименованием — прежнее имя
		}
	}
	return head, dirty, nil
}

// sliderOf — положение переключателя диалога; не заданное — balanced.
func sliderOf(x history.Session) string {
	if x.Slider == "" {
		return config.ModeBalanced
	}
	return x.Slider
}

func validSlider(v string) error {
	for _, s := range sliders {
		if v == s {
			return nil
		}
	}
	return fmt.Errorf("unknown swarm slider %q (allowed: cheap, balanced, quality)", v)
}

// swarmState собирает переключатель и прогоны диалога x.
func (s *Service) swarmState(ctx context.Context, x history.Session) (SwarmState, error) {
	st := SwarmState{Slider: sliderOf(x), Ceilings: map[string]int{}}
	// Неверный конфиг не мешает открыть диалог: потолки тогда — умолчания.
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		cfg = nil
	}
	for _, name := range sliders {
		if m, err := cfg.Mode(name); err == nil {
			st.Ceilings[name] = m.MaxPaidCalls
			if m.TestAuthor != "" {
				if st.TestAuthors == nil {
					st.TestAuthors = map[string]string{}
					st.ReserveLanes = map[string]string{}
					for id, p := range cfg.Profiles {
						if p.Kind == config.KindAPI {
							st.ReserveLanes[id] = "api"
						} else {
							st.ReserveLanes[id] = string(p.Lane)
						}
					}
				}
				st.TestAuthors[name] = m.TestAuthor
			}
		}
	}
	exec, execErr := s.execution(ctx, x.ID, 0, 0)
	if execErr == nil {
		x = exec
	}
	ready := s.SwarmReady(ctx, x.Repo)
	if execErr != nil && ready.Needs == "" {
		ready.Unavailable = execErr.Error()
	}
	st.Unavailable, st.Needs = ready.Unavailable, ready.Needs
	if st.Runs, err = s.opts.Store.Runs(ctx, x.ID); err != nil {
		return SwarmState{}, err
	}
	st.Proposals = map[int64]SwarmProposal{}
	for _, r := range st.Runs {
		if len(r.Toolchain) > 0 && (r.State == history.RunProposed || r.State == history.RunTrying) {
			st.Proposals[r.ID] = s.proposalOf(ctx, x.Repo, r)
		}
	}
	st.Progress = s.progress(x.ID)
	return st, nil
}

// newRun ставит прогон оркестратора с известным набором в очередь.
// Запуск кнопкой и предложение нового набора ждут подтверждения.
func (s *Service) newRun(ctx context.Context, d *dialog, x history.Session, fromModel bool, task, reason string, tc *SwarmToolchain) (history.Run, error) {
	if strings.TrimSpace(task) == "" {
		return history.Run{}, errors.New("the swarm task is empty")
	}
	if err := s.specGuard(ctx, x.ID, "swarm", false); err != nil {
		return history.Run{}, err
	}
	why, propose := s.swarmUnavailable(ctx, x.Repo)
	switch {
	case tc != nil && propose:
	case tc != nil && why == "":
		return history.Run{}, fmt.Errorf("the project already has %s: do not pass toolchain, the swarm uses it", s.activeToolchain(ctx, x.Repo))
	case why != "":
		return history.Run{}, errors.New(why)
	}
	head, dirty, err := projectBase(ctx, x.Repo)
	if err != nil {
		return history.Run{}, err
	}
	run := history.Run{SessionID: x.ID, FromModel: fromModel, Task: task, Reason: reason, Slider: sliderOf(x), Base: head, Dirty: dirty}
	if tc != nil {
		tc.Name = config.ToolchainCustom
		if _, err := tc.check(ctx, x.Repo, head); err != nil {
			return history.Run{}, err
		}
		if run.Toolchain, err = json.Marshal(tc); err != nil {
			return history.Run{}, err
		}
	}
	if fromModel && d.follow.Enabled() {
		f, e := s.bindRun(ctx, d, x, run)
		if e != nil {
			return history.Run{}, e
		}
		run.ReserveModel = x.Model
		run, e = s.opts.Store.AddFollowRun(ctx, run, tc == nil, &f)
		if e == nil {
			s.publishFollow(d, f)
		}
		return run, e
	}
	if fromModel && tc == nil {
		run.ReserveModel = x.Model
		return s.opts.Store.AddQueuedRun(ctx, run)
	}
	return s.opts.Store.AddRun(ctx, run)
}

// startSwarm — вызов start_swarm: с известным набором сразу в очередь, с новым — на подтверждение.
func (r *turnRun) startSwarm(c toolCall) (history.Run, error) {
	if r.model.recovering {
		return history.Run{}, errors.New("cannot start a swarm while recovering a task")
	}
	if r.model.swarm != "" {
		return history.Run{}, errors.New(r.model.swarm)
	}
	var in struct {
		Task      string          `json:"task"`
		Reason    string          `json:"reason"`
		Toolchain json.RawMessage `json:"toolchain"`
	}
	if err := json.Unmarshal(c.Input, &in); err != nil {
		return history.Run{}, fmt.Errorf("invalid start_swarm input: %w", err)
	}
	tc, err := readToolchainInput(in.Toolchain)
	if err != nil {
		return history.Run{}, err
	}
	ctx := context.Background()
	if r.remote {
		ctx = r.ctx
	}
	x, err := r.s.execution(ctx, r.d.id, 0, 0)
	if err != nil {
		return history.Run{}, err
	}
	if _, propose := r.s.swarmUnavailable(ctx, x.Repo); tc == nil && propose {
		return history.Run{}, errToolchainRequired
	}
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return history.Run{}, err
	}
	run, err := r.s.newRun(ctx, r.d, x, true, in.Task, in.Reason, tc)
	if err != nil {
		return history.Run{}, err
	}
	if run.State == history.RunQueued {
		r.s.emit(r.d, Event{Kind: EventRun, Run: &run})
		r.s.kick()
		return run, nil
	}
	p, err := r.card(history.PendingSwarm, SwarmCard{ToolUseID: c.ID, Run: run.ID})
	if err != nil {
		return history.Run{}, err
	}
	run.Card = p.ID
	return run, r.s.saveRun(ctx, r.d, run)
}

// ProposeSwarm — кнопка пользователя: прогон ждёт подтверждения без хода модели.
func (s *Service) ProposeSwarm(ctx context.Context, id, task string) (history.Run, error) {
	d, err := s.lock(ctx, id)
	if err != nil {
		return history.Run{}, err
	}
	defer d.mu.Unlock()
	x, err := s.execution(ctx, id, 0, 0)
	if err != nil {
		return history.Run{}, err
	}
	run, err := s.newRun(ctx, d, x, false, task, "", nil)
	if err != nil {
		return history.Run{}, fmt.Errorf("propose swarm run: %w", err)
	}
	s.emit(d, Event{Kind: EventRun, Run: &run})
	return run, nil
}

// proposed возвращает прогон, ждущий подтверждения; d.mu взят.
func (s *Service) proposed(ctx context.Context, d *dialog, id int64) (history.Run, error) {
	run, err := s.opts.Store.GetRun(ctx, d.id, id)
	if err != nil {
		return history.Run{}, err
	}
	if run.State != history.RunProposed {
		return history.Run{}, fmt.Errorf("swarm run %d is %s, not waiting for confirmation", id, run.State)
	}
	return run, nil
}

// EditSwarm меняет задачу и положение переключателя прогона до подтверждения.
func (s *Service) EditSwarm(ctx context.Context, id string, runID int64, task, slider string) error {
	if strings.TrimSpace(task) == "" {
		return errors.New("edit swarm run: the task is empty")
	}
	if err := validSlider(slider); err != nil {
		return fmt.Errorf("edit swarm run: %w", err)
	}
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	run, err := s.proposed(ctx, d, runID)
	if err != nil {
		return err
	}
	run.Task, run.Slider = task, slider
	return s.saveRun(ctx, d, run)
}

// saveRun записывает прогон и рассылает его; d.mu взят.
func (s *Service) saveRun(ctx context.Context, d *dialog, run history.Run) error {
	return s.saveRunWithProposal(ctx, d, run, nil)
}
func (s *Service) saveRunWithProposal(ctx context.Context, d *dialog, run history.Run, p *SwarmProposal) error {
	f, err := s.followTransition(ctx, d, run)
	if err != nil {
		return err
	}
	if err = s.opts.Store.SaveRunFollow(ctx, run, nil, f); err != nil {
		return err
	}
	if f != nil {
		s.publishFollow(d, *f)
	}
	if p != nil {
		s.emit(d, Event{Kind: EventRun, Run: &run, Proposal: p})
	} else {
		s.emitRun(ctx, d, run)
	}
	return nil
}

func (s *Service) emitRun(ctx context.Context, d *dialog, run history.Run) {
	ev := Event{Kind: EventRun, Run: &run}
	if p, ok := s.proposalFor(ctx, run); ok {
		ev.Proposal = &p
	}
	s.emit(d, ev)
}

// lockRun берёт диалог и прогон, ждущий подтверждения; open — у прогона открыта
// карточка оркестратора, и цикл, показавший её, вышел. Карточка, закрытая вместе с
// ходом (остановка) или первым подтверждением (прогон вернулся в proposed), прогон
// не держит: он ведётся как прогон с кнопки. d.mu взят при успехе.
func (s *Service) lockRun(ctx context.Context, id string, runID int64) (d *dialog, run history.Run, c SwarmCard, open bool, err error) {
	if d, err = s.lock(ctx, id); err != nil {
		return nil, history.Run{}, SwarmCard{}, false, err
	}
	run, err = s.proposed(ctx, d, runID)
	if err == nil && run.Card > 0 {
		open, c, err = s.swarmCard(ctx, d, run.Card)
		if err == nil && open && d.cancel != nil && !d.waitsFor(c.ToolUseID) {
			// Карточка видна раньше, чем вышел цикл; перепроверка — после ожидания.
			if err = d.waitLoop(ctx, nil); err == nil {
				open, c, err = s.swarmCard(ctx, d, run.Card)
			}
			if err == nil {
				run, err = s.proposed(ctx, d, runID)
			}
		}
	}
	if err != nil {
		d.mu.Unlock()
		return nil, history.Run{}, SwarmCard{}, false, err
	}
	return d, run, c, open, nil
}

// swarmCard читает открытую карточку роя; закрытая — open = false; d.mu взят.
func (s *Service) swarmCard(ctx context.Context, d *dialog, card int64) (bool, SwarmCard, error) {
	p, err := s.openCard(ctx, d, card, history.PendingSwarm)
	if errors.Is(err, history.ErrNotFound) {
		return false, SwarmCard{}, nil
	}
	if err != nil {
		return false, SwarmCard{}, err
	}
	var c SwarmCard
	if err := json.Unmarshal(p.Payload, &c); err != nil {
		return false, SwarmCard{}, fmt.Errorf("read swarm card %d: %w", card, err)
	}
	return true, c, nil
}

// ConfirmSwarm подтверждает прогон: он встаёт в очередь приложения. Если HEAD
// проекта сменился, прогон получает новую базу и снова ждёт (ErrBaseMoved).
func (s *Service) ConfirmSwarm(ctx context.Context, id string, runID int64) error {
	model, mErr := s.model(ctx, id)
	d, run, c, open, err := s.lockRun(ctx, id, runID)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if err := s.guardSpecRun(ctx, id, runID, false); err != nil {
		return err
	}
	if open && mErr != nil && !d.waitsFor(c.ToolUseID) {
		// Ход после подтверждения продолжить нечем: прогон ждёт, пока модель не починят.
		// Вызов claude, ждущий ответа, продолжает ход сам — модель ему не нужна.
		return fmt.Errorf("confirm swarm run: %w", mErr)
	}
	x, err := s.execution(ctx, id, runID, 0)
	if err != nil {
		return err
	}
	// У повторного выбора судьи (прогон уже был) база не важна: патчи сохранены.
	if run.TaskID == "" {
		head, dirty, err := projectBase(ctx, x.Repo)
		if err != nil {
			return err
		}
		if head != run.Base {
			run.Base, run.Dirty, run.Trial, run.Error = head, dirty, nil, ""
			return errors.Join(ErrBaseMoved, s.saveRun(ctx, d, run))
		}
		// Предложенный набор: пользователь мог его править, набор мог появиться.
		if len(run.Toolchain) > 0 {
			if err := s.checkToolchain(ctx, d, &run, x.Repo); err != nil {
				return err
			}
		}
	}
	if run.TaskID == "" {
		run.ReserveModel = x.Model
		if d.follow.Enabled() && run.ID == d.follow.RunID {
			_, dirty, e := projectBase(ctx, x.Repo)
			if e != nil {
				return e
			}
			run.Dirty = dirty
			f, e := s.bindRun(ctx, d, x, run)
			if e != nil {
				return e
			}
			if e = s.saveFollow(d, f); e != nil {
				return e
			}
		}
	}
	run.State, run.QueuedAt, run.Error = history.RunQueued, time.Now().UTC(), ""
	if err := s.saveRun(ctx, d, run); err != nil {
		return err
	}
	defer s.kick()
	if !open {
		return nil
	}
	text := fmt.Sprintf("The user confirmed swarm run %d (slider %s, base commit %s). It is queued and runs in the background; "+
		"its result will come in a later message. Do not wait for it and do not repeat its work.", run.ID, run.Slider, short(run.Base))
	if len(run.Toolchain) > 0 {
		text += " The proposed toolchain is tried on the base commit first; if the trial fails, you get a message that starts with \"Swarm run " +
			fmt.Sprint(run.ID) + "\" and the run waits for the user."
	}
	return s.answerCard(d, run.Card, c.ToolUseID, map[string]bool{"confirmed": true}, text, false, model)
}

// rejectRunLocked отклоняет прогон, ждущий подтверждения; d.mu взят,
// блокировку брать не нужно. Прогон, уже не ждущий подтверждения, не меняется.
func (s *Service) rejectRunLocked(ctx context.Context, d *dialog, runID int64, comment string, reported bool) error {
	run, err := s.proposed(ctx, d, runID)
	if err != nil {
		return err
	}
	run.Noted = reported
	run.State, run.Error = history.RunRejected, strings.TrimSpace(comment)
	return s.saveRun(ctx, d, run)
}

// RejectSwarm отклоняет прогон; оркестратор получает отказ с пояснением.
func (s *Service) RejectSwarm(ctx context.Context, id string, runID int64, comment string) error {
	model, mErr := s.model(ctx, id)
	d, run, c, open, err := s.lockRun(ctx, id, runID)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if err := s.rejectRunLocked(ctx, d, runID, comment, open); err != nil {
		return err
	}
	run.Error = strings.TrimSpace(comment)
	if !open {
		s.wakeFollow(d)
		return nil
	}
	text := "The user declined the swarm run"
	if run.Error != "" {
		text += ": " + run.Error
	}
	if mErr != nil && !d.waitsFor(c.ToolUseID) {
		// Модель недоступна: ход кончается отказом, оркестратор увидит его в истории.
		if err := s.resolve(d, run.Card, map[string]any{"confirmed": false, "comment": run.Error}); err != nil {
			return err
		}
		_, err := s.append(d, history.Message{Role: "user", Content: resultContent(c.ToolUseID, text, true)})
		return errors.Join(err, s.finish(d, history.TurnStopped, text))
	}
	return s.answerCard(d, run.Card, c.ToolUseID, map[string]any{"confirmed": false, "comment": run.Error}, text, true, model)
}

// answerCard закрывает карточку, пишет результат инструмента и продолжает ход; d.mu взят.
func (s *Service) answerCard(d *dialog, card int64, toolUseID string, answer any, text string, isError bool, model turnModel) error {
	if err := s.resolve(d, card, answer); err != nil {
		return err
	}
	saved, err := s.append(d, history.Message{Role: "user", Content: resultContent(toolUseID, text, isError)})
	if err != nil {
		return errors.Join(err, s.failCard(d, toolUseID, err))
	}
	return s.proceed(d, toolUseID, claudeAnswer{content: text, isError: isError, msg: saved.ID}, model)
}

// short — начало sha для текста модели.
func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
