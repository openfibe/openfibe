// Package chat — диалоги пользователя с оркестратором над рабочей копией проекта
// (add-gui, design §4.3): ходы, инструменты, вопросы, решения о командах, очередь.
// От окна приложения не зависит.
package chat

import (
	"context"
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/scheduler"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/secrets"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/snapshot"
	"github.com/openfibe/openfibe/internal/core/store"
	"github.com/openfibe/openfibe/internal/core/tooldiag"
	"github.com/openfibe/openfibe/internal/core/webfetch"
)

// Режимы диалога: Plan — только чтение и вопросы.
const (
	ModeBuild = "build"
	ModePlan  = "plan"
)

const (
	defaultMaxSteps       = 200
	defaultCommandTimeout = 10 * time.Minute
)

// ErrClosed — сервис закрыт.
var ErrClosed = errors.New("chat service is closed")

var errStopped = errors.New("stopped by the user")

// Options — зависимости и пределы сервиса.
type Options struct {
	WorktreeRoot   string // хранилище постоянных копий приложения
	Store          *history.Store
	BuildOnly      bool                                      // в приложении и старые, и новые диалоги работают в Build
	Config         func(repo string) (*config.Config, error) // читается перед каждым ходом
	Client         *native.StreamClient
	MaxSteps       int                             // 0 — 200 ответов модели на ход
	CommandTimeout time.Duration                   // 0 — 10 минут
	SkillRoots     func(repo string) []skills.Root // nil — скиллы не ищутся
	Reviewer       executor.Executor               // обязательное ревью задачи
	Explorer       executor.Executor               // nil — native.New
	SnapshotRoot   string                          // "" — snapshot.DefaultRoot
	// Swarm — fibe do и fibe select для прогонов роя; nil — рой в приложении недоступен.
	Swarm SwarmEngine
	// SwarmHistory — история журнала для планировщика прогона, как у fibe do; nil — без неё.
	SwarmHistory func(repo string, cfg *config.Config) []store.Cell
	// App — настройки приложения (app.yaml): оркестратор и режим новых диалогов,
	// команды без вопроса, срок снимков. nil — умолчания. Ошибка (битый app.yaml):
	// уборка снимков и рой отказывают, прочее идёт по умолчаниям.
	App func() (config.AppSettings, error)
	// Sandbox — песочница прогона роя из раздела sandbox конфига, когда она включена
	// в настройках приложения; nil — песочница недоступна.
	Sandbox func(ctx context.Context, cfg *config.Config) (sandbox.Env, error)
	// SaveToolchain записывает принятый набор в конфиг проекта (ключ toolchain, при
	// gateTimeoutMin > 0 ещё gate_timeout_min); nil — набор сохранить нечем, рой в
	// проекте без набора недоступен (swarm-unknown-toolchain).
	SaveToolchain func(repo string, tc config.ToolchainConfig, gateTimeoutMin int) error
	// Claude — программа claude для профилей claude_sub; "" — claude из PATH.
	Claude string
	// Keys — ключи моделей по API (kind api, chat-any-model); nil — ключей нет.
	Keys secrets.Store
	// Fetcher — чтение страниц web_fetch (chat-web); nil — webfetch.New с пределами по умолчанию.
	Fetcher WebFetcher
	// HelpersTimeout — срок проверки готовности поиска и роя (Helpers); 0 — 5 с.
	HelpersTimeout time.Duration
	// ToolDiag — приёмник типизированных событий диагностики отмен инструментов
	// (diagnose-tool-context-cancellation); действует только при
	// OPENFIBE_TOOL_DIAGNOSTICS=1. nil — диагностика выключена: результаты
	// инструментов, права и сроки она не меняет.
	ToolDiag tooldiag.Sink
	// UsageSink — приёмник наблюдений расхода попыток (complete-token-accounting):
	// ходы claude и codex фиксируют обращения и usage до записи в историю.
	// nil — учёт попыток не ведётся.
	UsageSink executor.UsageSink
}

// Queued — сообщение, ждущее окончания хода.
type Queued struct {
	local     *localJob
	selection *history.LocalAttempt
	Source    string     `json:"source,omitempty"`
	ID        int64      `json:"id"`
	Text      string     `json:"text"`
	Images    []ImageRef `json:"images,omitempty"` // ссылки на сохранённые картинки
}

// sameQueue — очереди из тех же сообщений: номера в очереди не повторяются.
func sameQueue(a, b []Queued) bool {
	return slices.EqualFunc(a, b, func(x, y Queued) bool { return x.ID == y.ID })
}

// State — снимок диалога; события с Seq не больше State.Seq в нём уже учтены.
type State struct {
	Local   []history.LocalAttempt `json:",omitempty"`
	Cleanup history.Cleanup
	Follow  history.Follow
	Session history.Session
	Turns   []history.Turn
	// Messages — все сообщения; с RevertedBy ≠ 0 убраны откатом: лента их прячет,
	// история даёт прочитать, модель их не видит.
	Messages []history.Message
	Pending  []history.Pending
	Queue    []Queued
	Partial  []native.StreamEvent // части ещё не законченного ответа, по блокам
	Context  ContextUse
	// Compactions — сжатия: сообщения до UpTo модель видит в сжатом виде; с RevertedBy ≠ 0
	// не действуют.
	Compactions []history.Compaction
	Agents      []AgentState // первый — оркестратор, дальше субагенты
	Accounting  *Accounting
	Usage       Usage // платные ходы и токены по моделям
	// Revert — последний откат диалога; nil — откатов не было. Отменить можно done
	// и applying, applying ещё и повторить.
	Revert *history.Revert
	Swarm  SwarmState
	// SandboxReady — у репозитория есть песочница: режим разрешений Sandbox доступен.
	SandboxReady bool
	Seq          uint64
}

// EventKind — вид события диалога.
type EventKind string

const EventCleanup EventKind = "cleanup"
const EventFollow EventKind = "follow"
const EventTask EventKind = "task"

const (
	EventSession  EventKind = "session"
	EventTurn     EventKind = "turn"
	EventMessage  EventKind = "message"
	EventDelta    EventKind = "delta"
	EventPending  EventKind = "pending"
	EventResolved EventKind = "resolved"
	EventQueue    EventKind = "queue"
	EventDeleted  EventKind = "deleted"
	EventContext  EventKind = "context"
	// EventCompaction — история для модели сжата.
	EventCompaction EventKind = "compaction"
	// EventUsage — изменился учёт платных ходов и токенов.
	EventUsage EventKind = "usage"
	EventAgent EventKind = "agent"
	// EventNotice — предупреждение пользователю; в базу не пишется.
	EventNotice EventKind = "notice"
	// EventRevert — откат или его отмена: сообщения и файлы могли измениться.
	EventRevert EventKind = "revert"
	// EventRun — прогон роя предложен или изменился.
	EventRun EventKind = "run"
	// EventRunProgress — событие идущего прогона (RunID, RunEvent); в базу не пишется.
	EventRunProgress EventKind = "run_progress"
)

// Event — изменение диалога; заполнено поле, соответствующее Kind.
type Event struct {
	Local     *history.LocalAttempt
	Cleanup   *history.Cleanup
	Follow    *history.Follow
	SessionID string
	Seq       uint64
	Kind      EventKind
	Session   *history.Session
	Turn      *history.Turn
	Message   *history.Message
	Delta     *native.StreamEvent
	Partial   []native.StreamEvent `json:",omitempty"` // остаток потока после сообщения ассистента
	Pending   *history.Pending
	Resolved  int64 // id закрытой карточки
	Queue     []Queued

	Context    *ContextUse
	Compaction *history.Compaction
	Accounting *Accounting
	Usage      *Usage
	Notice     string
	Agent      *AgentState
	Revert     *history.Revert
	Run        *history.Run
	Proposal   *SwarmProposal // данные карточки прогона с предложенным набором
	RunID      int64
	RunEvent   *run.Event
}

// Service ведёт диалоги; методы можно звать из разных горутин.
type Service struct {
	opts Options
	base context.Context
	stop context.CancelCauseFunc
	wg   sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	dialogs map[string]*dialog
	ledgers map[string]*usageJournal  // журналы попыток расхода по диалогам
	copies  map[string]chan struct{}  // замки рабочих копий
	windows map[string]int            // окна, сообщённые серверами моделей
	served  map[string]string         // модели стендов, чьи профили их не называют
	jobs    map[string]chan struct{}  // места субагентов по адресам стендов
	snaps   map[string]*snapshot.Repo // теневые репозитории по проектам
	subs    map[int]func(Event)
	nextSub int
	working bool // идёт разбор очереди прогонов
	swarms  map[string]*swarmJob
	pool    *scheduler.Pool
}

// dialog — состояние диалога в памяти; поля защищает mu.
type dialog struct {
	cleanupPreview               *history.Cleanup
	mergePreview, archiveConsent string
	preparingFollow              bool
	autoRun                      int64
	follow                       history.Follow
	gateCancel                   context.CancelFunc
	gateGeneration               int
	notes                        []string
	autoTurn                     int

	thinkingThrough int64
	id              string

	mu         sync.Mutex
	deleted    bool
	seq        uint64
	turn       int // идущий ход; 0 — хода нет
	reviewing  bool
	compacting bool                    // идёт Compact
	cancel     context.CancelCauseFunc // nil — цикл не работает: хода нет или он ждёт человека
	done       chan struct{}           // закрыт, когда цикл вышел
	hold       bool                    // пользователь остановил: очередь сама не уходит
	queue      []Queued
	lastQueued int64
	partial    []native.StreamEvent
	always     map[string]bool // команды, разрешённые до закрытия приложения
	sites      map[string]bool // сайты web_fetch, разрешённые до закрытия приложения (chat-web)
	decisions  map[int64]chan Decision
	main       AgentState   // оркестратор; Context считает Open
	agents     []AgentState // работающие субагенты

	wait *claudeWait           // вызов claude ждёт ответа на карточку
	run  *turnRun              // текущий цикл; читает только он сам через Approve
	sets map[string]*tools.Set // по режимам; трогает только цикл
}

// New создаёт сервис и помечает прерванными ходы, оборванные прошлым запуском.
func New(ctx context.Context, opts Options) (*Service, error) {
	if opts.Store == nil || opts.Config == nil || opts.Client == nil {
		return nil, errors.New("chat service: store, config and client are required")
	}
	if opts.MaxSteps <= 0 {
		opts.MaxSteps = defaultMaxSteps
	}
	if opts.CommandTimeout <= 0 {
		opts.CommandTimeout = defaultCommandTimeout
	}
	if opts.Explorer == nil {
		opts.Explorer = native.New(native.Options{})
	}
	if opts.HelpersTimeout <= 0 {
		opts.HelpersTimeout = defaultHelpersTimeout
	}
	if opts.Fetcher == nil {
		opts.Fetcher = webfetch.New(webfetch.Options{})
	}
	if _, err := opts.Store.Recover(ctx); err != nil {
		return nil, fmt.Errorf("chat service: %w", err)
	}
	if opts.BuildOnly {
		if err := opts.Store.ReplaceSessionMode(ctx, ModePlan, ModeBuild); err != nil {
			return nil, fmt.Errorf("start chats in build mode: %w", err)
		}
	}
	base, stop := context.WithCancelCause(context.Background())
	if opts.WorktreeRoot != "" {
		configFor := opts.Config
		db := opts.Store
		opts.Config = func(repo string) (*config.Config, error) {
			project, e := db.ProjectForRoot(base, repo)
			if e != nil {
				return nil, e
			}
			return configFor(project)
		}
		if save := opts.SaveToolchain; save != nil {
			opts.SaveToolchain = func(repo string, tc config.ToolchainConfig, timeout int) error {
				project, e := db.ProjectForRoot(base, repo)
				if e != nil {
					return e
				}
				return save(project, tc, timeout)
			}
		}
	}
	s := &Service{swarms: make(map[string]*swarmJob), pool: scheduler.NewPool(), opts: opts, dialogs: map[string]*dialog{}, copies: map[string]chan struct{}{}, windows: map[string]int{}, served: map[string]string{}, jobs: map[string]chan struct{}{}, snaps: map[string]*snapshot.Repo{}, subs: map[int]func(Event){}}
	s.base, s.stop = base, stop
	pending, err := opts.Store.PendingLocals(ctx)
	if err != nil {
		stop(err)
		return nil, err
	}
	for _, row := range pending {
		if e := s.releasePending(ctx, row.SessionID, &row.Attempt); e != nil {
			row.Attempt.Error = fmt.Sprintf("recover local index: %v", e)
			if saveErr := opts.Store.SaveLocal(ctx, row.SessionID, row.Attempt); saveErr != nil {
				stop(saveErr)
				return nil, errors.Join(e, saveErr)
			}
			continue
		}
		if row.Attempt.State == "applying" {
			s.reconcileLocal(ctx, row.SessionID, &row.Attempt)
		}
		if err := opts.Store.SaveLocal(ctx, row.SessionID, row.Attempt); err != nil {
			stop(err)
			return nil, err
		}
	}
	return s, nil
}

// Close прерывает ходы и ждёт их циклы. Прерванными ходы пометит Recover
// следующего запуска, а ждущие ответа останутся ждать.
func (s *Service) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.stop(ErrClosed)
	s.wg.Wait()
	return nil
}

// Subscribe подписывает fn на события всех диалогов. События диалога приходят
// по порядку; fn не должен звать сервис и ждать.
func (s *Service) Subscribe(fn func(Event)) (cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.nextSub
	s.nextSub++
	s.subs[id] = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, id)
	}
}

// emit рассылает событие; d.mu взят.
func (s *Service) emit(d *dialog, ev Event) {
	d.seq++
	ev.SessionID, ev.Seq = d.id, d.seq
	s.mu.Lock()
	fns := make([]func(Event), 0, len(s.subs))
	for _, fn := range s.subs {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// lock возвращает диалог со взятым d.mu.
func (s *Service) lock(ctx context.Context, id string) (*dialog, error) {
	d, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	if d.deleted {
		d.mu.Unlock()
		return nil, fmt.Errorf("chat session %q: %w", id, history.ErrNotFound)
	}
	return d, nil
}

func (s *Service) load(ctx context.Context, id string) (*dialog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	if d := s.dialogs[id]; d != nil {
		return d, nil
	}
	turns, err := s.opts.Store.Turns(ctx, id)
	if err != nil {
		return nil, err
	}
	d := &dialog{id: id, always: map[string]bool{}, sites: map[string]bool{}, decisions: map[int64]chan Decision{}, sets: map[string]*tools.Set{}}
	// Идущий после запуска ход ждёт ответа человека: остальные закрыл Recover.
	if n := len(turns); n > 0 && turns[n-1].State == history.TurnRunning {
		d.turn = turns[n-1].Number
	}
	if d.follow, err = s.opts.Store.Follow(ctx, id); err != nil {
		return nil, err
	}
	if d.follow.ArchiveDir != "" {
		if e := cleanArchiveTemp(id, d.follow.ArchiveDir); e != nil {
			d.follow = pausedFollow(d.follow, "finalization_blocked", e.Error())
		} else {
			d.follow.ArchiveDir = ""
		}
		if err = s.opts.Store.SaveFollow(ctx, id, d.follow); err != nil {
			return nil, err
		}
	}
	if rec := d.follow.Recovery; rec != nil && rec.Turn > 0 && rec.Turn == d.turn {
		d.autoTurn, d.autoRun = rec.Turn, rec.RunID
	}
	d.main = orchestrator(turns)
	s.dialogs[id] = d
	return d, nil
}

// Create создаёт диалог над рабочей копией repo с моделью по умолчанию.
func (s *Service) Create(ctx context.Context, repo string) (history.Session, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return history.Session{}, ErrClosed
	}
	key, err := store.RepoKey(repo)
	if err != nil {
		return history.Session{}, fmt.Errorf("create chat: %w", err)
	}
	cfg, err := s.opts.Config(key)
	if err != nil {
		return history.Session{}, fmt.Errorf("create chat: %w", err)
	}
	// Переключатель — как у последнего изменённого диалога проекта.
	slider := config.ModeBalanced
	if last, err := s.opts.Store.Sessions(ctx, key, ""); err != nil {
		return history.Session{}, fmt.Errorf("create chat: %w", err)
	} else if len(last) > 0 && validSlider(last[0].Slider) == nil {
		slider = last[0].Slider
	}
	app, _ := s.app() // битые настройки — режим и модель по умолчанию
	model := cfg.DefaultLocal
	// Профиль из настроек мог исчезнуть из конфига: тогда — default_local.
	if _, ok := cfg.Profiles[app.Orchestrator]; ok {
		model = app.Orchestrator
	}
	if m, err := cfg.Mode(slider); err == nil && m.Orchestrator != "" {
		model = m.Orchestrator
	}
	mode := ModeBuild
	if !s.opts.BuildOnly && app.NewChatMode == ModePlan {
		mode = ModePlan
	}
	created, err := s.opts.Store.CreateSession(ctx, history.Session{Repo: key, Model: model, Mode: mode, Slider: slider,
		Permissions: s.newPermissions(app, cfg)})
	return s.initialTree(ctx, created, err)
}

// app — настройки приложения; без опции — умолчания. При ошибке — умолчания и ошибка.
func (s *Service) app() (config.AppSettings, error) {
	if s.opts.App == nil {
		return config.AppSettings{}, nil
	}
	a, err := s.opts.App()
	if err != nil {
		return config.AppSettings{}, err
	}
	return a, nil
}

// List возвращает диалоги проекта от недавних к давним; repo "" — всех проектов.
func (s *Service) List(ctx context.Context, repo, query string) ([]history.Session, error) {
	if repo != "" {
		key, err := store.RepoKey(repo)
		if err != nil {
			return nil, fmt.Errorf("list chats: %w", err)
		}
		repo = key
	}
	return s.opts.Store.Sessions(ctx, repo, query)
}

// Open возвращает снимок диалога, согласованный с событиями по Seq.
func (s *Service) Open(ctx context.Context, id string) (State, error) {
	window, paid := s.known(ctx, id)
	d, err := s.lock(ctx, id)
	if err != nil {
		return State{}, err
	}
	defer d.mu.Unlock()
	st := State{Follow: d.follow, Queue: slices.Clone(d.queue), Partial: slices.Clone(d.partial), Seq: d.seq}
	if st.Cleanup, err = s.opts.Store.Cleanup(ctx, id); err != nil {
		return State{}, err
	}
	st.Cleanup = s.recoverCleanup(ctx, st.Cleanup)
	if st.Session, err = s.opts.Store.Session(ctx, id); err != nil {
		return State{}, err
	}
	if st.Local, err = s.opts.Store.LocalAttempts(ctx, id); err != nil {
		return State{}, err
	}
	if st.Turns, err = s.opts.Store.Turns(ctx, id); err != nil {
		return State{}, err
	}
	if st.Messages, err = s.opts.Store.Messages(ctx, id); err != nil {
		return State{}, err
	}
	if st.Compactions, err = s.opts.Store.Compactions(ctx, id); err != nil {
		return State{}, err
	}
	st.Context = contextUse(live(st.Messages), liveCompactions(st.Compactions), st.Session.Model, window)
	st.Context.Compacting = d.compacting
	if st.Pending, err = s.opts.Store.OpenPending(ctx, id); err != nil {
		return State{}, err
	}
	if st.Agents, err = s.agentStates(ctx, d, st, paid); err != nil {
		return State{}, err
	}
	if st.Usage, st.Accounting, err = s.usage(ctx, id, st.Turns, st.Messages, st.Compactions); err != nil {
		return State{}, err
	}
	st.Accounting.Version = st.Seq
	st.Compactions = slices.DeleteFunc(st.Compactions, vain) // сжатия не было, был только расход
	if last, ok, err := s.opts.Store.LastRevert(ctx, id); err != nil {
		return State{}, err
	} else if ok {
		st.Revert = &last
	}
	if st.Swarm, err = s.swarmState(ctx, st.Session); err != nil {
		return State{}, err
	}
	st.SandboxReady = s.sandboxReady(st.Session.Repo)
	return st, nil
}

// SetTitle переименовывает диалог.
func (s *Service) SetTitle(ctx context.Context, id, title string) error {
	if strings.TrimSpace(title) == "" {
		return errors.New("rename chat: title is empty")
	}
	return s.update(ctx, id, func(x *history.Session) { x.Title = title })
}

// SetModel выбирает профиль модели; действует со следующего хода.
func (s *Service) SetModel(ctx context.Context, id, model string) error {
	if err := s.update(ctx, id, func(x *history.Session) { x.Model = model }); err != nil {
		return err
	}
	return s.modelChanged(ctx, id)
}

// SetEffort сохраняет выбор только для модели, которую видел пользователь.
func (s *Service) SetEffort(ctx context.Context, id, model, level string) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return err
	}
	if x.Model != model {
		return errors.New("set effort: the chat model changed")
	}
	if level != "" {
		cfg, err := s.opts.Config(x.Repo)
		if err != nil {
			return fmt.Errorf("set effort: %w", err)
		}
		if !slices.Contains(cfg.Profiles[model].EffortLevels(), level) {
			return fmt.Errorf("set effort: unsupported level %q for profile %s", level, model)
		}
	}
	x.Effort = level
	if err := s.opts.Store.UpdateSession(ctx, x); err != nil {
		return err
	}
	return s.emitSession(ctx, d)
}

// modelChanged рассылает окно и состояние оркестратора новой модели.
func (s *Service) modelChanged(ctx context.Context, id string) error {
	// У другой модели и окно, и учёт свои.
	st, err := s.Open(ctx, id)
	if err != nil {
		return err
	}
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	s.emit(d, Event{Kind: EventContext, Context: &st.Context})
	if d.turn == 0 {
		s.emit(d, Event{Kind: EventAgent, Agent: &st.Agents[0]})
	}
	return nil
}

// SetMode выбирает режим; действует со следующего хода.
func (s *Service) SetMode(ctx context.Context, id, mode string) error {
	if mode != ModeBuild && mode != ModePlan {
		return fmt.Errorf("set chat mode: unknown mode %q", mode)
	}
	if s.opts.BuildOnly && mode == ModePlan {
		return errors.New("set chat mode: only build is available")
	}
	return s.update(ctx, id, func(x *history.Session) { x.Mode = mode })
}

// SetSlider записывает положение переключателя роя; оркестратор режима, если
// он задан, становится моделью диалога со следующего хода.
func (s *Service) SetSlider(ctx context.Context, id, slider string) error {
	if err := validSlider(slider); err != nil {
		return fmt.Errorf("set swarm slider: %w", err)
	}
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return err
	}
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return fmt.Errorf("set swarm slider: %w", err)
	}
	m, err := cfg.Mode(slider)
	if err != nil {
		return fmt.Errorf("set swarm slider: %w", err)
	}
	model := m.Orchestrator
	if err := s.update(ctx, id, func(x *history.Session) {
		x.Slider = slider
		if model != "" {
			x.Model = model
		}
	}); err != nil || model == "" || model == x.Model {
		return err
	}
	return s.modelChanged(ctx, id)
}

// SetDraft записывает ненабранное до конца сообщение.
func (s *Service) SetDraft(ctx context.Context, id, draft string) error {
	return s.update(ctx, id, func(x *history.Session) { x.Draft = draft })
}

func (s *Service) update(ctx context.Context, id string, change func(*history.Session)) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return err
	}
	previous := x
	change(&x)
	if previous.Model != x.Model {
		x.Effort = ""
	}
	if err := s.opts.Store.UpdateSession(ctx, x); err != nil {
		return err
	}
	if d.follow.Phase == "archive" && d.gateCancel != nil && previous.Permissions != x.Permissions {
		d.cancelGate()
		if err = s.pauseFollow(d, "stopped", "command permission changed, verify the archive request"); err != nil {
			return err
		}
	}
	if d.cancel != nil && d.run != nil && d.run.remote && (previous.Mode != x.Mode || previous.Model != x.Model || previous.Permissions != x.Permissions) {
		d.cancel(errRemote)
	}
	if x.Mode == ModePlan {
		err = s.pauseFollow(d, "plan_mode", "switch back to Build to resume")
	} else if sliderOf(x) == config.ModeCheap {
		err = s.pauseFollow(d, "cheap_mode", "switch from Cheap to a mode with a judge")
	}
	return errors.Join(err, s.emitSession(ctx, d))
}

// emitSession рассылает текущую запись диалога; d.mu взят.
func (s *Service) emitSession(ctx context.Context, d *dialog) error {
	x, err := s.opts.Store.Session(ctx, d.id)
	if err != nil {
		return err
	}
	s.emit(d, Event{Kind: EventSession, Session: &x})
	return nil
}

// Send начинает ход сообщением text с картинками images, а при идущем ходе
// ставит его в очередь. Всё проверяется до записи: негодное сообщение не уходит.
func (s *Service) Send(ctx context.Context, id, text string, images ...ImageInput) error {
	return s.sendWithSelection(ctx, id, text, nil, images...)
}

func (s *Service) sendWithSelection(ctx context.Context, id, text string, selection *history.LocalAttempt, images ...ImageInput) error {
	if strings.TrimSpace(text) == "" && len(images) == 0 {
		return errors.New("send message: text is empty")
	}
	x, err := s.execution(ctx, id, 0, 0)
	if err != nil {
		return err
	}
	// Негодное вложение видно сразу, а не когда до сообщения дойдёт очередь.
	att, err := attachments(ctx, x.Repo, text)
	if err != nil {
		return fmt.Errorf("send message: %w", err)
	}
	if n := len(images) + len(att.images); n > maxMessageImages {
		return fmt.Errorf("send message: at most %d images per message, got %d", maxMessageImages, n)
	}
	types := make([]string, len(images))
	for i, im := range images {
		if types[i], err = checkImage(im.Name, im.Data); err != nil {
			return fmt.Errorf("send message: %w", err)
		}
	}
	if len(images)+len(att.images) > 0 {
		if err := s.checkModelImages(ctx, x); err != nil {
			return fmt.Errorf("send message: %w", err)
		}
	}
	item := Queued{Source: "user", Text: text, selection: selection}
	for i, im := range images {
		ref := ImageRef{Name: im.Name, MediaType: types[i]}
		if ref.ID, err = s.opts.Store.PutImage(ctx, id, types[i], im.Data); err != nil {
			return fmt.Errorf("send message: %w", err)
		}
		item.Images = append(item.Images, ref)
	}
	return s.begin(ctx, id, &item)
}

// begin начинает ход очередью и сообщением text (nil — только очередью). Конфигурация,
// файлы и скиллы читаются без замка диалога, поэтому очередь потом сверяется.
func (s *Service) begin(ctx context.Context, id string, text *Queued) error {
	for {
		d, err := s.lock(ctx, id)
		if err != nil {
			return err
		}
		if text != nil && text.Source == "swarm" && d.follow.Enabled() {
			d.notes = append(d.notes, text.Text)
			d.mu.Unlock()
			return nil
		}
		busy := d.busy()
		separate := func(q Queued) bool {
			_, apply := implementationCommand(q.Text)
			return q.local != nil || q.Source == "user" && apply
		}
		if busy || text != nil && len(d.queue) > 0 && (separate(*text) || slices.ContainsFunc(d.queue, separate)) {
			if text != nil {
				d.hold = false
				d.lastQueued++
				q := *text
				q.ID = d.lastQueued
				d.queue = append(d.queue, q)
				s.emit(d, Event{Kind: EventQueue, Queue: slices.Clone(d.queue)})
			}
			d.mu.Unlock()
			if !busy {
				text = nil
				continue
			}
			return nil
		}
		if text == nil && d.hold {
			d.mu.Unlock()
			return nil
		}
		queue := slices.Clone(d.queue)
		d.mu.Unlock()

		texts := slices.Clone(queue)
		if text != nil {
			texts = append(texts, *text)
		}
		if len(texts) == 0 {
			return nil
		}
		// Команда реализации и локальное задание не делят ход с соседними сообщениями.
		if separate(texts[0]) {
			texts = texts[:1]
		} else if i := slices.IndexFunc(texts, separate); i >= 0 {
			texts = texts[:i]
		}
		var model turnModel
		if job := texts[0].local; job != nil {
			model, err = s.modelFor(ctx, id, job.attempt.Profile, job.profileKey)
			if err == nil && (model.mode != ModeBuild || model.follow || model.stages || model.repo != job.root || model.profile.Lane != config.LaneFree || !canScout(model.profile)) {
				err = errors.New("local task settings changed")
			}
			if err == nil && model.catalog != nil && model.catalog.Applies(explicitSkill(model.catalog, texts[0].Text), texts[0].Text) {
				err = errors.New("project skills require regular chat")
			}
			if err != nil && len(queue) > 0 && ctx.Err() == nil {
				cause := err
				d, e := s.lock(ctx, id)
				if e != nil {
					return e
				}
				if d.busy() || d.hold || !sameQueue(queue, d.queue) {
					d.mu.Unlock()
					continue
				}
				if e = s.cancelQueuedLocal(d, 0, "failed", cause.Error()); e != nil {
					d.mu.Unlock()
					return e
				}
				s.emit(d, Event{Kind: EventNotice, Notice: cause.Error()})
				d.mu.Unlock()
				continue
			}
			model.local = job
		} else {
			model, err = s.model(ctx, id)
		}
		model.consumed = min(len(queue), len(texts))
		if err != nil {
			return fmt.Errorf("send message: %w", err)
		}
		var msgs []history.Message
		var notices []string
		if model.local != nil {
			msgs = []history.Message{{Role: "user", Content: textContent(texts[0].Text)}}
		} else {
			msgs, notices, err = s.compose(ctx, id, model, texts)
		}
		if err != nil {
			return fmt.Errorf("send message: %w", err)
		}

		if d, err = s.lock(ctx, id); err != nil {
			return err
		}
		if d.busy() || model.follow != d.follow.Enabled() || !sameQueue(queue, d.queue) || text == nil && d.hold {
			d.mu.Unlock()
			continue
		}
		defer d.mu.Unlock()
		for _, n := range notices {
			s.emit(d, Event{Kind: EventNotice, Notice: n})
		}
		if model.mode == ModeBuild && model.local == nil && texts[0].Source == "user" {
			if change, ok := implementationCommand(texts[0].Text); ok {
				if err := s.requestImplementation(ctx, id, change, nil, true); err != nil {
					return err
				}
				model.reviewChange = change
			}
		}
		return s.start(d, model, msgs)
	}
}

// При отказе убираем только одно задание, не меняя путь соседних сообщений.
func (s *Service) cancelQueuedLocal(d *dialog, i int, state, reason string) error {
	choice := d.queue[i].selection
	if job := d.queue[i].local; job != nil {
		choice = &job.attempt
	}
	if choice != nil {
		a := *choice
		a.State, a.Error = state, reason
		if err := s.publishLocal(d, a); err != nil {
			return err
		}
	}
	d.queue = slices.Delete(slices.Clone(d.queue), i, i+1)
	s.emit(d, Event{Kind: EventQueue, Queue: slices.Clone(d.queue)})
	return nil
}

// Unqueue убирает сообщение из очереди.
func (s *Service) Unqueue(ctx context.Context, id string, queued int64) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.queue, func(q Queued) bool { return q.ID == queued })
	if i < 0 {
		return fmt.Errorf("remove queued message %d: %w", queued, history.ErrNotFound)
	}
	if err := s.cancelQueuedLocal(d, i, "cancelled", "removed from queue"); err != nil {
		return err
	}
	if len(d.queue) == 0 {
		s.wakeFollow(d)
	}
	return nil
}

// Stop останавливает идущий ход и ждёт его окончания; очередь остаётся на месте.
func (s *Service) Stop(ctx context.Context, id string) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	d.cancelGate()
	if err = s.pauseFollow(d, "stopped", "stopped by the user"); err != nil {
		return err
	}
	d.hold = true
	turn := d.turn
	if !d.busy() {
		return nil
	}
	if err := d.waitLoop(ctx, errStopped); err != nil {
		return err
	}
	if turn == 0 || d.turn != turn {
		return nil
	}
	// Цикла нет, а ход идёт: он ждал ответа человека.
	return s.finish(d, history.TurnStopped, errStopped.Error())
}

// ActiveSessions возвращает отсортированные id занятых диалогов для обзора рабочих копий.
func (s *Service) ActiveSessions() []string {
	// Снимок под s.mu; d.mu берут после её снятия, чтобы не инвертировать порядок.
	s.mu.Lock()
	dialogs := make([]*dialog, 0, len(s.dialogs))
	for _, d := range s.dialogs {
		dialogs = append(dialogs, d)
	}
	s.mu.Unlock()
	out := []string{}
	for _, d := range dialogs {
		// При смене ветки обзор уже держит замок папки, которого может ждать
		// диалог. До следующей проверки считаем такой диалог занятым.
		busy := true
		if d.mu.TryLock() {
			busy = d.busy()
			d.mu.Unlock()
		}
		if busy {
			out = append(out, d.id)
		}
	}
	slices.Sort(out)
	return out
}

// busy — идёт ход или сжатие: сообщения становятся в очередь.
func (d *dialog) busy() bool { return d.turn != 0 || d.compacting || d.reviewing }

// waitLoop ждёт выхода цикла; cause не nil — прерывает его. d.mu взят при входе и выходе.
func (d *dialog) waitLoop(ctx context.Context, cause error) error {
	if d.cancel == nil {
		return nil
	}
	if cause != nil {
		d.cancel(cause)
	}
	done := d.done
	d.mu.Unlock()
	defer d.mu.Lock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Delete останавливает ход и удаляет диалог со всеми записями.
func (s *Service) Delete(ctx context.Context, id string) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	d.hold = true
	for d.cancel != nil {
		if err := d.waitLoop(ctx, errStopped); err != nil {
			return err
		}
	}
	if d.deleted {
		return nil
	}
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return err
	}
	// Ссылки снимков — до записи: иначе они пережили бы диалог. Объекты, не убранные
	// сейчас, уберёт следующая уборка.
	// Снимки обоих поколений: прежнего (папка проекта) и копии диалога.
	roots := []string{x.Repo}
	if tree, e := s.opts.Store.Tree(ctx, id); e != nil {
		return e
	} else if tree.ID != "" {
		roots = append(roots, tree.Root)
	}
	var pruneErr error
	for _, root := range roots {
		e := s.forget(ctx, root, []string{id}, nil)
		if e != nil && !errors.Is(e, errPrune) {
			return fmt.Errorf("delete chat: remove its snapshots: %w", e)
		}
		pruneErr = errors.Join(pruneErr, e)
	}
	s.stopSwarmOf(id)
	if err := s.opts.Store.DeleteSession(ctx, id); err != nil {
		return err
	}
	d.deleted = true
	s.mu.Lock()
	delete(s.dialogs, id)
	delete(s.ledgers, id)
	s.mu.Unlock()
	s.emit(d, Event{Kind: EventDeleted})
	if pruneErr != nil {
		return fmt.Errorf("chat deleted, but %w", pruneErr)
	}
	return nil
}
