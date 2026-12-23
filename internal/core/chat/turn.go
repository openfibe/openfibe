package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/tooldiag"
)

// maxReplyTokens — предел одного ответа модели, как у native.
const maxReplyTokens = 16384

// Decision — решение человека о команде; Always — до закрытия приложения
// не спрашивать об этом же тексте в этом диалоге.
type Decision struct {
	Allow   bool   `json:"allow"`
	Always  bool   `json:"always"`
	Comment string `json:"comment"`
}

// CommandCard — содержимое карточки history.PendingCommand.
type CommandCard struct {
	ToolUseID string   `json:"tool_use_id"`
	Command   string   `json:"command"`
	Secrets   []string `json:"secrets"` // файлы секретов, названные в команде
}

// turnModel — модель и режим, взятые в начале хода.
type turnModel struct {
	reviewChange                  string
	local                         *localJob
	consumed                      int
	recoveryGuard                 *recoveryGuard
	follow, automatic, recovering bool
	name                          string // имя профиля
	profile                       config.Profile
	mode                          string
	repo                          string
	project                       string
	window                        int // окно контекста; 0 — неизвестно
	catalog                       *skills.Catalog
	skills                        []executor.SkillRef
	rules                         string // AGENTS.md
	// rulesInfo — состояние AGENTS.md; instructions — инструкции пользователя из настроек (без пробелов по краям).
	rulesInfo    rulesInfo
	instructions string
	// snapshot — метаданные источников промпта, собранные вместе с ним (без Skills);
	// prompt — сам промпт этого сбора, чтобы адаптеры отправляли именно его.
	prompt   string
	snapshot InstructionSnapshot
	scout    scout  // кому поручать поиск
	swarm    string // почему рой не предложить; "" — start_swarm объявлен
	// swarmToolchain — start_swarm объявлен вторым видом: у проекта нет набора, и оркестратор предлагает его.
	swarmToolchain bool
	key            string // ключ API профиля kind api; в историю и события не попадает
	// session — номер разговора: ID диалога; заголовком уходит только адресу OpenCode (opencode-go, design §2).
	session string
	stages  bool
	task    history.TaskRef
}

// turnRun — один запуск цикла хода.
type turnRun struct {
	reviewChange    atomic.Pointer[string]
	remote          bool // вызов stdio, который не должен продолжаться без клиента
	diagID          string
	reads           atomic.Uint64
	s               *Service
	d               *dialog
	ctx             context.Context
	turn            int
	compactionOwner string
	model           turnModel
	set             *tools.Set
	// stateMu защищает call, tool, last, abort и callAborts: независимые
	// чтения могут идти параллельно с изменяющим вызовом, а привязка действия
	// к вызову берётся из контекста (callIdentity), а не из этих полей.
	stateMu    sync.Mutex
	call       string           // id исполняемого вызова (последний, для путей без контекста)
	tool       string           // имя исполняемого инструмента
	last       int64            // последнее сообщение диалога: место действий в истории
	callAborts map[string]error // сбой снимка по id вызова, для внешних вызовов
	copy       chan struct{}
	held       bool            // замок рабочей копии взят этим циклом
	abort      error           // ход нельзя продолжать: снимок после действия не записан
	cl         *claudeRun      // запуск claude или codex; nil — ход ведёт fibe сам
	manual     bool            // сжатие по кнопке (Compact), а не внутри хода
	imagesOnce sync.Once       // lazy-инициализация imagesOK при параллельных чтениях
	imagesOK   bool            // видит ли модель картинки (imagesShown)
	missed     map[string]bool // правки во вложенных репозиториях, о которых уже сказано
	paused     bool            // последний ответ — pause_turn: ход продолжает тот же ответ (chat-web)
}

// callIdentity — привязка одного вызова к его ToolUseID и сообщению, в котором
// он записан. Идёт в контексте исполнения (r.ctx), а не в полях хода, чтобы
// параллельные чтения не переписывали привязку изменяющего вызова.
type callIdentity struct {
	id      string
	name    string
	msg     int64
	httpCtx context.Context // HTTP-запрос вызова: отмена ожидания разрешения; nil — ждать в ctx исполнения
}

type callIdentityKey struct{}

func withCallIdentity(ctx context.Context, id, name string, msg int64, httpCtx context.Context) context.Context {
	return context.WithValue(ctx, callIdentityKey{}, callIdentity{id: id, name: name, msg: msg, httpCtx: httpCtx})
}

func callIdentityOf(ctx context.Context) (callIdentity, bool) {
	v, ok := ctx.Value(callIdentityKey{}).(callIdentity)
	return v, ok
}

// callIDOf — ToolUseID вызова из контекста, иначе последнее установленное поле.
func (r *turnRun) callIDOf(ctx context.Context) string {
	if v, ok := callIdentityOf(ctx); ok && v.id != "" {
		return v.id
	}
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	return r.call
}

func (r *turnRun) setCall(c toolCall) {
	r.stateMu.Lock()
	r.call, r.tool = c.ID, c.Name
	r.stateMu.Unlock()
}

func (r *turnRun) setCallID(id string) {
	r.stateMu.Lock()
	r.call = id
	r.stateMu.Unlock()
}

func (r *turnRun) setLast(id int64) {
	r.stateMu.Lock()
	r.last = id
	r.stateMu.Unlock()
}

func (r *turnRun) maxLast(id int64) {
	r.stateMu.Lock()
	if id > r.last {
		r.last = id
	}
	r.stateMu.Unlock()
}

// lastCall — снимок привязки для путей без контекста вызова (локальный цикл).
func (r *turnRun) lastCall() (msg int64, tool, id string) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	return r.last, r.tool, r.call
}

// recordAbort запоминает сбой снимка: общий для хода и по вызову, если он есть
// в контексте, чтобы параллельное чтение не приписало чужой сбой к себе.
func (r *turnRun) recordAbort(ctx context.Context, err error) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	r.abort = err
	if v, ok := callIdentityOf(ctx); ok && v.id != "" {
		if r.callAborts == nil {
			r.callAborts = map[string]error{}
		}
		r.callAborts[v.id] = err
	}
}

func (r *turnRun) abortFor(ctx context.Context) error {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if v, ok := callIdentityOf(ctx); ok && v.id != "" {
		return r.callAborts[v.id]
	}
	return r.abort
}

// toolSkills собирает каталог invoke_skill. Встроенная инструкция поиска
// доступна только модели и не участвует в выборе скиллов по тексту задачи.
func (m *turnModel) toolSkills() []executor.SkillRef {
	var refs []executor.SkillRef
	fallback := isCodex(m.profile) && m.scout.name != ""
	if m.catalog != nil {
		for _, sk := range m.catalog.Skills {
			refs = append(refs, executor.SkillRef{Name: sk.Name, Description: sk.Description, Body: skills.StubBody(sk)})
			if sk.Name == "multi-agent" {
				fallback = false
			}
		}
		// Даже неразобранный скилл занимает имя в каталоге.
		for _, problem := range m.catalog.Problems {
			if problem.Name == "multi-agent" {
				fallback = false
			}
		}
	}
	if fallback {
		refs = append(refs, executor.SkillRef{
			Name:        "multi-agent",
			Description: `Before using OpenFibe explore, load this skill with invoke_skill({"name":"multi-agent"}).`,
			Body:        multiAgentSkill,
		})
	}
	slices.SortFunc(refs, func(a, b executor.SkillRef) int { return strings.Compare(a.Name, b.Name) })
	return refs
}

// model читает диалог и его профиль модели.
func (s *Service) model(ctx context.Context, id string) (turnModel, error) {
	return s.modelFor(ctx, id, "", "")
}

// Сверяем фактического получателя до доступа к ключу и загрузки контекста.
func (s *Service) modelFor(ctx context.Context, id, override, expectedKey string) (turnModel, error) {
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return turnModel{}, err
	}
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return turnModel{}, err
	}
	// Чужой конфиг не решает, куда уйдёт код: проверка — до любого запроса.
	if err := run.CheckRepoTrust(ctx, cfg); err != nil {
		return turnModel{}, err
	}
	if override != "" && override != x.Model {
		x.Effort = ""
		x.Model = override
	}
	if x.Model == "" {
		return turnModel{}, errors.New("no model is selected")
	}
	p, ok := cfg.Profiles[x.Model]
	if !ok {
		return turnModel{}, fmt.Errorf("model profile %q is not configured", x.Model)
	}
	if expectedKey != "" && !(p.Kind == config.KindLocalStand && p.Model == "") && profileKey(p) != expectedKey {
		return turnModel{}, fmt.Errorf("recovery profile %q changed, restore the approved provider and model or enable carry to end again", override)
	}
	p.Effort = x.Effort
	if p.Effort == "" {
		mode, err := cfg.Mode(sliderOf(x))
		if err != nil {
			return turnModel{}, err
		}
		p.Effort = mode.OrchestratorEffort(x.Model)
	}
	if p.Effort != "" && !slices.Contains(p.EffortLevels(), p.Effort) {
		return turnModel{}, fmt.Errorf("reset unsupported effort %q for profile %s", p.Effort, x.Model)
	}
	var key string
	switch {
	case isClaude(p):
		// Claude ведёт свой цикл (§6): стенд и его активная модель не нужны.
		if why := s.claudeMissing(p); why != "" {
			return turnModel{}, errors.New(why)
		}
	case isCodex(p):
		if why := codexMissing(p); why != "" {
			return turnModel{}, errors.New(why)
		}
	case p.Kind == config.KindAPI:
		var why string
		if key, why = s.apiKey(ctx, p); why != "" {
			return turnModel{}, errors.New(why)
		}
	case p.Kind != config.KindLocalStand || strings.TrimSpace(p.BaseURL) == "":
		return turnModel{}, fmt.Errorf("model profile %q cannot run a chat: a local_stand profile with base_url is required", x.Model)
	default:
		if p, err = s.active(ctx, p); err != nil {
			return turnModel{}, err
		}
	}
	if expectedKey != "" && profileKey(p) != expectedKey {
		return turnModel{}, fmt.Errorf("recovery model changed for profile %q", override)
	}
	name := x.Model
	project := x.Repo
	x, err = s.execution(ctx, id, 0, 0)
	if err != nil {
		return turnModel{}, err
	}
	f, err := s.opts.Store.Follow(ctx, id)
	if err != nil {
		return turnModel{}, err
	}
	m := turnModel{follow: f.Enabled(), name: name, profile: p, mode: x.Mode, repo: x.Repo, project: project, key: key, session: x.ID}
	if m.rules, m.rulesInfo, err = repoRules(x.Repo); err != nil {
		return turnModel{}, err
	}
	app, err := s.app()
	if err != nil {
		return turnModel{}, fmt.Errorf("read app settings: %w", err)
	}
	if task, ok, err := s.opts.Store.ActiveTask(ctx, id); err != nil {
		return turnModel{}, err
	} else if ok {
		m.stages = task.Policy.Profile != ""
		m.task = history.TaskRef{TaskID: task.ID, Version: task.Policy.Version}
	}
	m.instructions = strings.TrimSpace(app.Instructions)
	if s.opts.SkillRoots != nil {
		if m.catalog, err = skills.Discover(s.opts.SkillRoots(x.Repo), cfg.Skills.AllowShell); err != nil {
			return turnModel{}, err
		}
	}
	m.scout = scoutOf(cfg)
	m.skills = m.toolSkills()
	m.swarm = "start_swarm is not available in Plan mode: the user has to switch the chat to Build"
	if m.mode != ModePlan {
		var propose bool
		if m.swarm, propose = s.swarmUnavailable(ctx, x.Repo); propose {
			m.swarm, m.swarmToolchain = "", true
		}
	}
	m.window = s.window(ctx, p)
	m.prompt, m.snapshot = buildPrompt(m)
	return m, nil
}

// start начинает ход сообщениями msgs и опустошает очередь; d.mu взят, хода нет.
func (s *Service) start(d *dialog, model turnModel, msgs []history.Message) error {
	ctx := context.Background()
	// Сообщение пользователя во время гейта продолжает обычная модель.
	// Для правок на этом ходе всё равно требуется та же контрольная точка.
	if f := d.follow; f.State == "active" && f.Recovery != nil && f.Recovery.Delivered && !model.recovering {
		t, err := s.opts.Store.Tree(ctx, d.id)
		if err != nil {
			return err
		}
		g := newRecoveryGuard(t, f)
		g.Profile, g.ProfileKey = "", ""
		model.recoveryGuard = g
	}
	onlyNotes := len(msgs) == 0
	if onlyNotes {
		msgs = []history.Message{{Role: "user", Content: textContent(strings.Join(d.notes, "\n"))}}
	}
	note, err := s.revertNote(ctx, d.id)
	if err != nil {
		return err
	}
	if note != "" {
		msgs = slices.Clone(msgs)
		msgs[0].Content = withText(msgs[0].Content, note)
	}
	// Итоги прогонов, которых оркестратор ещё не видел, — к первому сообщению хода.
	var results string
	var due []history.Run
	if model.local == nil {
		results, due, err = s.swarmNote(ctx, d)
	}
	if err != nil {
		return err
	}
	if results != "" {
		msgs = slices.Clone(msgs)
		msgs[0].Content = withText(msgs[0].Content, results)
	}
	if model.local == nil && !onlyNotes && len(d.notes) > 0 {
		msgs = slices.Clone(msgs)
		msgs[0].Content = withText(msgs[0].Content, strings.Join(d.notes, "\n"))
	}
	turn, err := s.startFollowTurn(d, model)
	if err != nil {
		return err
	}
	d.turn = turn.Number
	d.hold = false
	// Привязка и семейство этого хода уже есть в журнале.
	ready, err := s.TaskReadiness(ctx, d.id)
	if err != nil {
		return errors.Join(err, s.finish(d, history.TurnFailed, err.Error()))
	}
	model.task = history.TaskRef{TaskID: ready.TaskID, Version: ready.Version}
	model.stages = ready.Status != Unassessed
	if model.stages {
		if err := s.opts.Store.SaveTaskWork(ctx, d.id, ready.TaskID, history.TaskWork{Head: ready.HeadSHA, Inputs: ready.inputs, External: ready.ExternalChanges}); err != nil {
			return errors.Join(err, s.finish(d, history.TurnFailed, err.Error()))
		}
		msgs = slices.Clone(msgs)
		msgs[0].Content = withText(msgs[0].Content, taskNote(ready))
	}
	// После сообщения прежние откаты не отменить.
	if err := s.opts.Store.SealReverts(ctx, d.id); err != nil {
		return errors.Join(err, s.finish(d, history.TurnFailed, err.Error()))
	}
	s.emit(d, Event{Kind: EventTurn, Turn: &turn})
	s.emitUsage(d)
	if err = s.saveTurnInput(ctx, d, model, msgs, due); err != nil {
		return errors.Join(err, s.finish(d, history.TurnFailed, err.Error()))
	}
	d.main = AgentState{Role: RoleOrchestrator, Turn: d.turn, Title: firstText(msgs[len(msgs)-1].Content), StartedAt: turn.StartedAt}
	// Первое сообщение даёт диалогу название, а каждое — место в списке.
	if err := s.emitSession(ctx, d); err != nil {
		return errors.Join(err, s.finish(d, history.TurnFailed, err.Error()))
	}
	s.launch(d, model)
	return nil
}

// Отметки о доставке меняем после записи всего входа, пока d.mu взят.
func (s *Service) saveTurnInput(ctx context.Context, d *dialog, m turnModel, msgs []history.Message, due []history.Run) error {
	ids := make([]int64, 0, len(due)+1)
	for _, r := range due {
		ids = append(ids, r.ID)
	}
	var update *history.Follow
	f := d.follow
	// Итог мог уйти с сообщением пользователя раньше автоматического хода.
	deliveredFailure := f.Code == "run_failed" && slices.Contains(ids, f.RunID)
	if (m.automatic || deliveredFailure) && f.Notice != "" {
		f.Notice = ""
		update = &f
	}
	if m.recovering {
		rec := *f.Recovery
		if !rec.Delivered {
			ids = append(ids, rec.RunID)
		}
		rec.Turn, rec.Delivered = d.turn, true
		f.Recovery = &rec
		update = &f
	}
	saved, err := s.opts.Store.AppendTurnInput(ctx, d.id, d.turn, msgs, ids, update)
	if err != nil {
		return err
	}
	if m.local == nil {
		d.notes = nil
	}
	if len(d.queue) > 0 {
		if m.consumed > 0 && m.consumed < len(d.queue) {
			d.queue = slices.Clone(d.queue[m.consumed:])
		} else {
			d.queue = nil
		}
		s.emit(d, Event{Kind: EventQueue, Queue: slices.Clone(d.queue)})
	}
	for _, msg := range saved {
		if msg.Selection != nil {
			choice := *msg.Selection
			choice.MessageID, choice.State = msg.ID, "chat"
			s.emit(d, Event{Kind: "local", Local: &choice})
			msg.Selection = nil
		}
		s.emit(d, Event{Kind: EventMessage, Message: &msg})
	}
	if update != nil {
		s.publishFollow(d, *update)
	}
	for _, r := range due {
		r.Noted = true
		s.emitRun(ctx, d, r)
	}
	return nil
}

// launch запускает цикл идущего хода; d.mu взят.
func (s *Service) launch(d *dialog, model turnModel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	if s.copies[model.repo] == nil {
		s.copies[model.repo] = make(chan struct{}, 1)
	}
	ctx, cancel := context.WithCancelCause(s.base)
	r := &turnRun{s: s, d: d, ctx: ctx, turn: d.turn, model: model, copy: s.copies[model.repo]}
	if r.diagSink() != nil {
		r.diagID = tooldiag.NewID()
	}
	if prev := d.run; prev != nil && prev.turn == r.turn {
		r.reviewChange.Store(prev.reviewChange.Load())
		r.diagID = prev.diagID
		r.reads.Store(prev.reads.Load())
	}
	done := make(chan struct{})
	d.cancel, d.done, d.run = cancel, done, r
	if r.diagID != "" {
		d.cancel = func(cause error) {
			if errors.Is(cause, errStopped) && ctx.Err() == nil {
				r.diagEmit(tooldiag.Event{Kind: tooldiag.KindTurnStop, Cause: tooldiag.CauseTurn})
			}
			cancel(cause)
		}
	}
	d.main.State, d.main.Model, d.main.Paid = AgentRunning, model.name, model.profile.Lane == config.LanePaid
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel(nil)
		state, reason := r.loop()
		r.flushJournalErrs()
		d.mu.Lock()
		d.cancel, d.partial = nil, nil
		// Закрытие приложения хода не заканчивает (§4.3, Close).
		closing := errors.Is(context.Cause(ctx), ErrClosed)
		if state != "" && !closing {
			finishErr := s.finish(d, state, reason)
			if r.model.mode == ModeBuild && finishErr == nil && state == history.TurnDone && ctx.Err() == nil {
				change := r.model.reviewChange
				if selected := r.reviewChange.Load(); selected != nil {
					change = *selected
				}
				if change != "" {
					v, readErr := s.SpecStatus(ctx, d.id)
					if readErr != nil {
						s.emit(d, Event{Kind: EventNotice, Notice: readErr.Error()})
					}
					if readErr != nil || v.State != "select" || v.Change != change || v.Reason != pendingPreview || d.gateCancel != nil || d.follow.Enabled() {
						change = ""
					}
				}
				if change != "" {
					close(done)
					s.emit(d, Event{Kind: EventTask})
					if err := s.reviewLocked(s.base, d, "", change); err != nil {
						d.mu.Lock()
						s.emit(d, Event{Kind: EventNotice, Notice: "run spec review: " + err.Error()})
						d.mu.Unlock()
					}
					return
				}
			}
		}
		next := !closing && len(d.queue) > 0 && (state == history.TurnDone || state == history.TurnLimit)
		close(done)
		if !next && !closing && state != "" {
			s.wakeFollow(d)
		}
		d.mu.Unlock()
		if next {
			s.sendQueue(d)
		}
	}()
}

// sendQueue отправляет очередь после окончания хода; при сбое она остаётся.
func (s *Service) sendQueue(d *dialog) {
	if err := s.begin(s.base, d.id, nil); err != nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		err = errors.Join(err, s.pauseFollow(d, "turn_failed", err.Error()))
		s.emit(d, Event{Kind: EventNotice, Notice: err.Error()})
	}
}

// finish заканчивает идущий ход и закрывает его карточки; d.mu взят.
func (s *Service) finish(d *dialog, state history.TurnState, reason string) error {
	ctx := context.Background()
	open, _ := s.opts.Store.OpenPending(ctx, d.id)
	err := s.opts.Store.FinishTurn(ctx, d.id, d.turn, state, reason)
	t := history.Turn{SessionID: d.id, Number: d.turn, State: state, Reason: reason}
	if err != nil {
		t.State, t.Reason = history.TurnFailed, err.Error()
	} else if turns, tErr := s.opts.Store.Turns(ctx, d.id); tErr == nil && len(turns) > 0 {
		t = turns[len(turns)-1]
	}
	if d.run != nil && d.run.turn == d.turn && d.run.model.stages {
		if v, e := s.TaskReadiness(ctx, d.id); e != nil {
			s.emit(d, Event{Kind: EventNotice, Notice: e.Error()})
		} else if v.TaskID != 0 && v.Status != Unassessed {
			if e := s.opts.Store.SaveTaskWork(ctx, d.id, v.TaskID, history.TaskWork{Head: v.HeadSHA, Inputs: v.inputs}); e != nil {
				s.emit(d, Event{Kind: EventNotice, Notice: e.Error()})
			}
		}
	}
	d.turn = 0
	if e := s.afterFollowTurn(d, t); e != nil {
		s.emit(d, Event{Kind: EventNotice, Notice: e.Error()})
	}
	clear(d.decisions)
	for _, p := range open {
		s.emit(d, Event{Kind: EventResolved, Resolved: p.ID})
	}
	s.emit(d, Event{Kind: EventTurn, Turn: &t})
	d.main.State, d.main.Action, d.main.EndedAt = string(t.State), "", t.EndedAt
	s.emitMain(d)
	return err
}

// append записывает сообщение идущего хода; d.mu взят.
func (s *Service) append(d *dialog, m history.Message) (history.Message, error) {
	return s.recordMessage(d, m, false, nil)
}

// Отдельный вызов из прошлого ответа Codex не завершает уже начатый текст.
func (s *Service) recordMessage(d *dialog, m history.Message, keepText bool, registered func(history.Message)) (history.Message, error) {
	m.SessionID, m.Turn = d.id, d.turn
	m, err := s.opts.Store.AppendMessage(context.Background(), m)
	if err != nil {
		return history.Message{}, err
	}
	if registered != nil {
		registered(m)
	}
	ev := Event{Kind: EventMessage, Message: &m}
	if m.Role == "assistant" {
		if keepText {
			d.partial = slices.DeleteFunc(d.partial, func(p native.StreamEvent) bool { return p.Kind != native.StreamText })
			ev.Partial = slices.Clone(d.partial)
		} else {
			d.partial = nil
		}
	}
	s.emit(d, ev)
	if m.Role == "assistant" {
		s.emitUsage(d)
	}
	return m, nil
}

func (r *turnRun) append(m history.Message) (history.Message, error) {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return r.s.append(r.d, m)
}

const (
	readingInterval = 4
	readingNote     = "[note: your own reading is paid; hand project investigation to explore, its subagents run on a free local model]"
)

func isReading(c toolCall) bool {
	switch c.Name {
	case "read_file", "grep", "glob":
		return true
	case "terminal":
		var args struct{ Command string }
		return json.Unmarshal(c.Input, &args) == nil && tools.IsReadOnlyCommand(args.Command)
	}
	return false
}

func (r *turnRun) startReading(c toolCall) string {
	if r.model.profile.Lane == config.LanePaid && isReading(c) &&
		r.reads.Add(1)%readingInterval == 0 && r.model.scout.name != "" {
		return "\n\n" + readingNote
	}
	return ""
}

// loop ведёт ход от записанной истории до его конца; пустое состояние — ход
// ждёт ответа человека. Всё состояние — в истории, поэтому продолжение после
// ответа или перезапуска ничем не отличается от начала.
func (r *turnRun) loop() (history.TurnState, string) {
	if r.model.local != nil {
		return r.localLoop()
	}
	fail := func(err error) (history.TurnState, string) { return history.TurnFailed, err.Error() }
	if err := r.prepareTools(); err != nil {
		return fail(err)
	}
	if isClaude(r.model.profile) {
		return r.claudeLoop(r.claudeOnce)
	}
	if isCodex(r.model.profile) {
		return r.claudeLoop(r.codexOnce)
	}
	for {
		msgs, err := r.s.opts.Store.Messages(context.Background(), r.d.id)
		if err != nil {
			return fail(err)
		}
		msgs = live(msgs)
		for _, c := range openCalls(msgs, r.turn) {
			if r.ctx.Err() != nil {
				break
			}
			r.setLast(msgs[len(msgs)-1].ID)
			note := r.startReading(c)
			res, waits := r.exec(c)
			if waits {
				return "", ""
			}
			content, err := r.toolContent(c.ID, res, note)
			if err != nil {
				return fail(err)
			}
			m, err := r.append(history.Message{Role: "user", Content: content})
			if err != nil {
				return fail(err)
			}
			msgs = append(msgs, m)
			if abort := r.abortFor(r.ctx); abort != nil {
				return fail(abort)
			}
		}
		if r.ctx.Err() != nil {
			return history.TurnStopped, errStopped.Error()
		}
		if msgs[len(msgs)-1].Role == "assistant" && !r.paused {
			return history.TurnDone, ""
		}
		if r.steps(msgs) >= r.s.opts.MaxSteps {
			return history.TurnLimit, fmt.Sprintf("step limit reached (%d model replies)", r.s.opts.MaxSteps)
		}
		if state, reason := r.ask(msgs); state != "" {
			return state, reason
		}
	}
}

// steps — число ответов модели в этом ходе.
func (r *turnRun) steps(msgs []history.Message) int {
	n := 0
	for _, m := range msgs {
		if m.Turn == r.turn && m.Role == "assistant" {
			n++
		}
	}
	return n
}

// ask запрашивает один ответ модели и записывает его; непустое состояние кончает ход.
func (r *turnRun) ask(msgs []history.Message) (history.TurnState, string) {
	r.paused = false
	request, err := r.request(msgs)
	if err != nil && r.ctx.Err() == nil {
		return history.TurnFailed, err.Error()
	}
	specs := r.specs()
	r.act("")
	send := func(request []native.Message) (native.StreamReply, error) {
		full, err := r.withImages(request)
		if err != nil {
			return native.StreamReply{}, err
		}
		return r.s.opts.Client.Send(r.ctx, r.model.stream(native.StreamRequest{
			MaxTokens: maxReplyTokens, System: r.model.prompt, Messages: full, Tools: specs,
			WebSearch: searches(r.model.profile), OnAttempt: r.trackUsage("orchestrator"),
		}), r.delta)
	}
	// Отказы могут прийти в любом порядке. На каждый вид восстановления
	// даём одну попытку в пределах этого шага.
	var reply native.StreamReply
	var filtered, compacted bool
	for {
		reply, err = send(request)
		if err == nil || r.ctx.Err() != nil {
			break
		}
		var refusal *native.ModelError
		switch {
		case errors.As(err, &refusal) && refusal.Status == 400 &&
			strings.Contains(refusal.Message, "Invalid `signature` in `thinking` block"):
			if filtered || len(msgs) == 0 {
				return history.TurnFailed, err.Error()
			}
			filtered = true
			r.d.mu.Lock()
			r.d.thinkingThrough = max(r.d.thinkingThrough, msgs[len(msgs)-1].ID)
			r.d.mu.Unlock()
			// Берём уже готовое сжатие без повторной проверки порога.
			request, _, err = r.assemble(msgs)
		case tooLong(err):
			if !compacted {
				compacted = true
				request, err = r.compact(msgs, request, true)
			}
			if tooLong(err) || errors.Is(err, ErrNothingToCompact) {
				err = fmt.Errorf("the dialogue does not fit into the context window even after compaction: %w", err)
			}
		}
		if err != nil || r.ctx.Err() != nil {
			break
		}
	}
	if r.ctx.Err() != nil {
		return history.TurnStopped, errors.Join(errStopped, r.keepPartial()).Error()
	}
	if err != nil {
		return history.TurnFailed, err.Error()
	}
	m := history.Message{Role: "assistant", Content: reply.Content, Model: r.model.name,
		InputTokens:  reply.Usage.InputTokens + reply.Usage.CacheCreationInputTokens,
		CachedTokens: reply.Usage.CacheReadInputTokens, OutputTokens: reply.Usage.OutputTokens}
	if m, err = r.append(m); err != nil {
		return history.TurnFailed, err.Error()
	}
	u := contextUse([]history.Message{m}, nil, r.model.name, r.model.window)
	r.account(append(msgs, m), u)
	r.emitContext(u)
	if reply.StopReason == "max_tokens" && len(callsOf(reply.Content)) == 0 {
		return history.TurnFailed, "model reply was cut off by the output limit"
	}
	// Сервис прервал долгий поиск: ход продолжает запросом без нового сообщения (chat-web §4).
	r.paused = reply.StopReason == "pause_turn"
	return "", ""
}

// delta показывает часть ответа и копит её для Open.
func (r *turnRun) delta(ev native.StreamEvent) {
	d := r.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if ev.Kind == native.StreamRetry {
		d.partial = nil
	} else if i := slices.IndexFunc(d.partial, func(p native.StreamEvent) bool { return p.Index == ev.Index && p.Kind == ev.Kind }); i >= 0 {
		d.partial[i].Text += ev.Text
	} else {
		d.partial = append(d.partial, ev)
	}
	r.s.emit(d, Event{Kind: EventDelta, Delta: &ev})
}

// keepPartial записывает текст ответа, полученный до остановки.
func (r *turnRun) keepPartial() error {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	var text strings.Builder
	for _, p := range r.d.partial {
		if p.Kind == native.StreamText {
			text.WriteString(p.Text)
		}
	}
	if strings.TrimSpace(text.String()) == "" {
		return nil
	}
	_, err := r.s.append(r.d, history.Message{Role: "assistant", Content: textContent(text.String()), Model: r.model.name})
	return err
}

// prepareTools берёт набор инструментов режима. Набор живёт столько же, сколько
// диалог в памяти: он помнит файлы, созданные оркестратором.
func (r *turnRun) prepareTools() error {
	if r.set = r.d.sets[r.model.mode]; r.set != nil {
		return nil
	}
	opts := tools.Options{Root: r.model.repo, Mode: executor.ModeReadOnly, TerminalTimeout: r.s.opts.CommandTimeout, Images: true}
	if r.model.mode != ModePlan {
		opts.Mode = executor.ModeImplement
		// go mod нужна сеть, а из белого списка go работает без неё: пусть спрашивает.
		opts.Allow = slices.DeleteFunc(tools.AllowList(opts.Mode), func(c string) bool { return c == "go mod" })
		opts.Approve = func(ctx context.Context, req tools.ApprovalRequest) (tools.Decision, error) {
			return r.d.run.approve(ctx, req)
		}
		opts.Change = func(ctx context.Context, path string, do func() tools.Result) tools.Result {
			return r.d.run.change(ctx, path, do)
		}
	}
	set, err := tools.New(opts)
	if err != nil {
		return err
	}
	r.set, r.d.sets[r.model.mode] = set, set
	return nil
}

// exec исполняет вызов; waits — вопрос показан, и ход ждёт человека.
func (r *turnRun) exec(c toolCall) (tools.Result, bool) { return r.execContext(r.ctx, c) }
func (r *turnRun) execContext(ctx context.Context, c toolCall) (res tools.Result, waits bool) {
	if r.s.opts.WorktreeRoot != "" {
		current, e := r.s.execution(ctx, r.d.id, 0, 0)
		if e != nil {
			if r.model.follow && c.Name == "commit_step" {
				r.d.mu.Lock()
				e = errors.Join(e, r.s.pauseFollow(r.d, "wrong_branch", e.Error()))
				r.d.mu.Unlock()
			}
			return tools.Result{Content: e.Error(), IsError: true}, false
		}
		if current.Repo != r.model.repo {
			return tools.Result{Content: "worktree changed", IsError: true}, false
		}
	}
	executor.RecordTool(r.usageSink(), fmt.Sprintf("turn-%d", r.turn), "orchestrator", r.model.name, r.band())
	r.setCall(c)
	r.act(strings.TrimSpace(c.Name + " " + native.ToolTarget(c.Input)))
	switch c.Name {
	case applyTool, "commit_step":
		return r.followTool(ctx, c), false
	case "run_stage":
		return r.stageTool(ctx, c.Input), false
	case "list_sessions", "read_session", "swarm_status", "stop_swarm":
		data, err := r.sessionTool(c)
		if err != nil {
			return tools.Result{Content: err.Error(), IsError: true}, false
		}
		return tools.Result{Content: string(data)}, c.Name == "stop_swarm"
	case "ask_user":
		if err := r.question(c); err != nil {
			return tools.Result{Content: err.Error(), IsError: true}, false
		}
		return tools.Result{}, true
	case "start_swarm":
		run, err := r.startSwarm(c)
		if err != nil {
			return tools.Result{Content: err.Error(), IsError: true}, false
		}
		if run.State == history.RunProposed {
			return tools.Result{}, true
		}
		r.d.mu.Lock()
		detail := ""
		if f := r.d.follow; f.Enabled() && f.RunID == run.ID {
			detail = fmt.Sprintf(" Task: %s. Skipped files: %v.", f.Item, run.Dirty)
		}
		r.d.mu.Unlock()
		return tools.Result{Content: fmt.Sprintf("Swarm run %d (slider %s, base commit %s) is queued and runs in the background. "+
			"Its result will come in a later message. Do not wait for it and do not repeat its work.", run.ID, run.Slider, short(run.Base)) + detail}, false
	case "implement_spec":
		if err := r.specSignal(ctx, c); err != nil {
			return followError(err), false
		}
		return tools.Result{Content: "Review requested. If no change is selected, call implement_spec with its name. End this turn to start automatic review by both configured reviewers. Wait for both approvals."}, false
	case "invoke_skill":
		if r.model.mode != ModePlan {
			if err := r.specSignal(ctx, c); err != nil {
				return followError(err), false
			}
		}
		if len(r.model.skills) == 0 {
			break
		}
		content, isErr := native.InvokeSkill(r.model.skills, c.Input)
		return tools.Result{Content: content, IsError: isErr}, false
	case "explore":
		if r.model.scout.name == "" {
			break
		}
		return r.explore(c.Input), false
	case "web_fetch":
		return r.webFetch(ctx, c.Input), false
	case "attempt_completion": // не объявлен: ход кончается ответом без вызовов
		return tools.Result{Content: "unknown tool: " + c.Name, IsError: true}, false
	case "write_file", "edit_file", "terminal":
		if r.model.recovering {
			r.d.mu.Lock()
			blocked := r.d.follow.Code == "recovery_blocked"
			r.d.mu.Unlock()
			if blocked {
				return followError(errors.New("recovery is blocked, wait for the user")), false
			}
		}
		if err := r.lockCopy(ctx); err != nil {
			return tools.Result{Content: "interrupted: " + err.Error(), IsError: true}, false
		}
		defer r.unlockCopy()
		if c.Name == "terminal" && !isReading(c) {
			if err := r.s.specGuard(ctx, r.d.id, "direct", false); err != nil {
				return followError(err), false
			}
		}
	}
	return r.set.Exec(ctx, c.Name, c.Input), false
}

func (r *turnRun) lockCopy(ctx context.Context) error {
	end := tooldiag.Begin(ctx, r.diagSink(), "copy_lock")
	select {
	case r.copy <- struct{}{}:
		end(tooldiag.OutcomeOK)
		r.stateMu.Lock()
		r.held = true
		r.stateMu.Unlock()
		if guard := r.model.recoveryGuard; guard != nil {
			if err := r.s.verifyRecovery(ctx, r.d.id, guard); err != nil {
				r.unlockCopy()
				r.d.mu.Lock()
				defer r.d.mu.Unlock()
				return errors.Join(err, r.s.pauseFollow(r.d, "recovery_blocked", err.Error()))
			}
		}
		return nil
	case <-ctx.Done():
		end(tooldiag.OutcomeCancelled)
		return ctx.Err()
	}
}

func (r *turnRun) unlockCopy() {
	r.stateMu.Lock()
	if !r.held {
		r.stateMu.Unlock()
		return
	}
	r.held = false
	r.stateMu.Unlock()
	<-r.copy
}

// approve показывает карточку команды и ждёт решения, не держа рабочую копию.
func (r *turnRun) approve(ctx context.Context, req tools.ApprovalRequest) (decision tools.Decision, err error) {
	return r.approveIn(ctx, req, r.model.repo)
}

func (r *turnRun) approveIn(ctx context.Context, req tools.ApprovalRequest, root string) (decision tools.Decision, err error) {
	if r.model.recovering {
		defer func() {
			if !decision.Allow && err == nil {
				r.d.mu.Lock()
				defer r.d.mu.Unlock()
				err = r.s.pauseFollow(r.d, "recovery_blocked", strings.TrimSpace("grant permission for the recovery command: "+decision.Refusal+" "+decision.Comment))
			}
		}()
	}
	d := r.d
	d.mu.Lock()
	if d.always[req.Command] || r.s.allowed(req.Command) {
		d.mu.Unlock()
		return tools.Decision{Allow: true}, nil
	}
	// Режим разрешений читается в момент решения (chat-permissions, design §3).
	switch r.s.permissions(d.id) {
	case PermAllow:
		d.mu.Unlock()
		return tools.Decision{Allow: true}, nil
	case PermDeny:
		d.mu.Unlock()
		return tools.Decision{Refusal: denyCommand}, nil
	case PermSandbox:
		d.mu.Unlock()
		env, why := r.commandSandbox(root)
		if why != "" {
			return tools.Decision{Refusal: why}, nil
		}
		return tools.Decision{Allow: true, In: env}, nil
	}
	p, err := r.card(history.PendingCommand, CommandCard{ToolUseID: r.callIDOf(ctx), Command: req.Command, Secrets: req.Secrets})
	if err != nil {
		d.mu.Unlock()
		return tools.Decision{}, err
	}
	answer := make(chan Decision, 1)
	d.decisions[p.ID] = answer
	d.mu.Unlock()

	// Ожидание решения отменяет только HTTP-запрос вызова: исполнение после
	// согласия идёт в ctx хода, и разрыв HTTP начатую команду не отменяет.
	r.unlockCopy()
	got, waitCtx, external := r.waitCommand(ctx, answer)
	// Отменённую карточку закрываем до ожидания уже допущенных чтений.
	if external {
		if got.Allow && waitCtx.Err() == nil && ctx.Err() == nil {
			r.cl.access.Lock()
		} else {
			defer r.cl.access.Lock()
		}
	}
	d.mu.Lock()
	err = d.acceptCommand(ctx, waitCtx, req.Command, got)
	if err == nil {
		d.mu.Unlock()
		if !got.Allow {
			return tools.Decision{Comment: got.Comment}, nil
		}
		if err := r.lockCopy(ctx); err != nil {
			return tools.Decision{}, err
		}
		return tools.Decision{Allow: true}, nil
	}
	defer d.mu.Unlock()
	if d.decisions[p.ID] == answer {
		if err := r.s.resolve(d, p.ID, Decision{}); err != nil {
			return tools.Decision{}, fmt.Errorf("cancel approval: %w", err)
		}
		delete(d.decisions, p.ID)
		d.main.State = AgentRunning
		r.s.emitMain(d)
	}
	return tools.Decision{}, err
}

// allowed — команда есть в списке настроек приложения (точный текст без крайних пробелов).
func (s *Service) allowed(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	app, _ := s.app() // битые настройки — команд без вопроса нет
	return slices.ContainsFunc(app.AllowedCommands, func(c string) bool { return strings.TrimSpace(c) == cmd })
}

// card записывает и показывает карточку; d.mu взят.
func (r *turnRun) card(kind history.PendingKind, payload any) (history.Pending, error) {
	if c, ok := payload.(QuestionCard); ok && r.model.recoveryGuard != nil {
		c.Recovery = r.model.recoveryGuard
		payload = c
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return history.Pending{}, fmt.Errorf("build card: %w", err)
	}
	if r.remote {
		// После сбоя процесса клиента у этой карточки уже не будет.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
			return history.Pending{}, errRemote
		}
		fields["openfibe_remote"] = json.RawMessage("true")
		raw = mustJSON(fields)
	}
	p, err := r.s.opts.Store.AddPending(context.Background(),
		history.Pending{SessionID: r.d.id, Turn: r.turn, Kind: kind, Payload: raw})
	if err != nil {
		return history.Pending{}, err
	}
	r.s.emit(r.d, Event{Kind: EventPending, Pending: &p})
	r.d.main.State = AgentWaiting
	r.s.emitMain(r.d)
	return p, nil
}

// openCard возвращает открытую карточку вида kind; d.mu взят.
func (s *Service) openCard(ctx context.Context, d *dialog, id int64, kind history.PendingKind) (history.Pending, error) {
	cards, err := s.opts.Store.OpenPending(ctx, d.id)
	if err != nil {
		return history.Pending{}, err
	}
	for _, p := range cards {
		if p.ID == id && p.Kind == kind {
			return p, nil
		}
	}
	return history.Pending{}, fmt.Errorf("open %s card %d: %w", kind, id, history.ErrNotFound)
}

// resolve закрывает карточку ответом; d.mu взят.
func (s *Service) resolve(d *dialog, id int64, answer any) error {
	raw, err := json.Marshal(answer)
	if err != nil {
		return fmt.Errorf("build answer: %w", err)
	}
	if err := s.opts.Store.ResolvePending(context.Background(), id, raw); err != nil {
		return err
	}
	s.emit(d, Event{Kind: EventResolved, Resolved: id})
	return nil
}

// Decide отвечает на карточку команды или чтения страницы (chat-web).
func (s *Service) Decide(ctx context.Context, id string, card int64, dec Decision) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	p, err := s.openCard(ctx, d, card, history.PendingCommand)
	if errors.Is(err, history.ErrNotFound) {
		if p, err = s.openCard(ctx, d, card, history.PendingFetch); err == nil {
			err = s.decideFetch(d, p, dec)
		}
		if err != nil {
			return err
		}
	} else {
		if err != nil {
			return err
		}
		var c CommandCard
		if err := json.Unmarshal(p.Payload, &c); err != nil {
			return fmt.Errorf("read command card: %w", err)
		}
		if err := s.resolve(d, card, dec); err != nil {
			return err
		}

	}
	if answer := d.decisions[card]; answer != nil {
		delete(d.decisions, card)
		d.main.State = AgentRunning
		s.emitMain(d)
		answer <- dec
	}
	return nil
}

// Вызывается под d.mu при принятии ответа, включая гонку ответа с отменой.
func (d *dialog) acceptCommand(ctx, request context.Context, cmd string, got Decision) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := request.Err(); err != nil {
		return err
	}
	if got.Allow && got.Always {
		d.always[cmd] = true
	}
	return nil
}

// waitCommand временно отдаёт доступ к файлам. approveIn возвращает
// исключительный доступ до запуска команды или после закрытия карточки.
func (r *turnRun) waitCommand(ctx context.Context, answer <-chan Decision) (Decision, context.Context, bool) {
	waitCtx := ctx

	v, external := callIdentityOf(ctx)
	external = external && v.httpCtx != nil && !isIndependentToolCall(v.name)
	if external {
		waitCtx = v.httpCtx
		r.cl.access.Unlock()
	}
	var got Decision
	select {
	case got = <-answer:
	case <-waitCtx.Done():
	case <-ctx.Done():
	}
	return got, waitCtx, external
}
