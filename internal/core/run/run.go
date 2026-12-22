// Package run — композиционный корень и фасад запуска задачи (fibe run) и
// диагностики стенда (fibe doctor). Вся бизнес-логика возвращает типизированные
// структуры без CLI/ANSI-рендеринга.
package run

import (
	"context"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/scheduler"
	"github.com/openfibe/openfibe/internal/core/timing"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/planner"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/stand"
	"github.com/openfibe/openfibe/internal/core/store"
	"github.com/openfibe/openfibe/internal/core/swarm"
	"github.com/openfibe/openfibe/internal/core/testauthor"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// DefaultGateTimeout — срок гейта, если он не задан ни флагом, ни gate_timeout_min.
const DefaultGateTimeout = 5 * time.Minute

// ResolveGateTimeout выбирает срок гейта: d, если он больше нуля; иначе
// gate_timeout_min конфигурации, если он больше нуля; иначе DefaultGateTimeout.
func ResolveGateTimeout(d time.Duration, cfg *config.Config) time.Duration {
	if d > 0 {
		return d
	}
	if cfg != nil && cfg.GateTimeoutMin > 0 {
		return time.Duration(cfg.GateTimeoutMin) * time.Minute
	}
	return DefaultGateTimeout
}

// Status отражает итоговый статус прогона задачи.
type Status string

const (
	StatusReadyForReview         Status = "READY_FOR_REVIEW"
	StatusReadyForReviewUnjudged Status = "READY_FOR_REVIEW_UNJUDGED"
	StatusNeedsHuman             Status = "NEEDS_HUMAN"
	// StatusJudgeUnavailable — штатный исход: платный судья вернул отказ (лимит/таймаут).
	// Артефакты и зелёные патчи сохранены, выбор можно допрогнать fibe select.
	StatusJudgeUnavailable Status = "JUDGE_UNAVAILABLE"
	// StatusInterrupted — конечный статус прерванного сигналом прогона (D-012):
	// артефакты сохранены, начатые платные вызовы учтены, fibe select не допрогоняется.
	StatusInterrupted Status = "INTERRUPTED"
)

// Slider задаёт позицию ползунка «цена <-> качество».
type Slider string

const (
	SliderCheap    Slider = "cheap"
	SliderBalanced Slider = "balanced"
	SliderQuality  Slider = "quality"
)

// StandProber — узкий интерфейс опроса локального стенда на стороне потребителя.
type StandProber interface {
	Probe(ctx context.Context, profile config.Profile) (*stand.ProbeResult, error)
}

// RunSpec описывает входные параметры одного запуска fibe run.
type RunSpec struct {
	ReserveModel *string // nil — оркестратор режима, иначе выбор диалога при постановке в очередь
	TaskID       string
	RepoRoot     string
	TaskPrompt   string
	// Class — класс задачи из store.Classes; пусто — класс не указан.
	Class   string
	BaseRef string
	GateCmd string
	// Pkgs — пакеты Go для гейта по умолчанию (--pkgs); только у набора go.
	Pkgs string
	// Project — каталог подпроекта (--project, swarm-subprojects); "" — набор корня.
	Project string
	// Toolchain — набор инструментов проекта; nil — RunTask определяет его
	// по конфигу и манифестам (swarm-any-language).
	Toolchain   *toolchain.Toolchain
	GateMode    gate.Mode
	FrozenTests []string
	Slider      Slider
	// ExecutorOverride переопределяет исполнитель локального профиля прогона
	// ("" — поле профиля, cli или native); платный профиль не меняется.
	ExecutorOverride string
	N                int
	MaxPaidCalls     int // жёсткий потолок платных вызовов (<= 0 — дефолт по ползунку)
	// EntryMode — вход продуктa: "do" для fibe do; пусто — fibe run.
	EntryMode string
	// PlanPaidCalls — вызовы планировщика, потраченные до прогона (fibe do).
	PlanPaidCalls int
	// PlanUsage — счёт планировщика до прогона (fibe do); эмиттер начинает с него.
	PlanUsage *Usage
	// PlanUsageDetail — детали учёта попыток планировщика в составе снимка
	// прогона как неперекрывающийся остаток.
	PlanUsageDetail *UsageDetail
	// Plan — исполняемый план (пишется в plan.json каталога прогона; nil — плана нет).
	Plan *planner.Saved
	// Skills — имена --skill по порядку; SkillRoots — корни поиска скиллов
	// (nil — скиллы не ищутся, design add-skills-loader §3).
	Skills      []string
	SkillRoots  []skills.Root
	ForceProbes bool
	KeepProbes  *bool
	// SkipReviewers — не запускать ревьюеров режима (бенч: на метрики они не
	// влияют, а платные вызовы тратят).
	SkipReviewers bool
	// mode — действующие параметры режима; заполняет RunTask.
	mode             config.Mode
	IsolatedSnapshot bool
	AgentTimeout     time.Duration
	RepairTimeout    time.Duration
	GateTimeout      time.Duration
	Config           *config.Config
	// Sandbox — среда исполнения кода кандидата и всех гейтов прогона
	// (design add-sandbox §6); nil — машина пользователя. Проверяется до
	// опроса стенда и уходит в каждый запрос исполнителю.
	Sandbox sandbox.Env
	// OnEvent — колбэк прогресса; вызывается последовательно, nil — no-op.
	OnEvent  func(Event)
	OnTiming func(*timing.Summary)
	// appliedSkills и skillWarnings — результат подготовки скиллов до прогона;
	// копируются в отчёт при его создании (заполняет RunTask, не CLI).
	appliedSkills []skills.Applied
	skillWarnings []string
	// skillCatalog — каталог скиллов для кандидатов роя (design add-native-skills §3);
	// без корней поиска — nil.
	skillCatalog []executor.SkillRef
}

// RunReport — типизированный отчёт о прогоне задачи (сохраняется в report.json и отдаётся CLI/GUI).
type RunReport struct {
	Generation   []scheduler.Sample `json:"generation,omitempty"`
	Timing       *timing.Summary    `json:"timing,omitempty"`
	RecoveryGate RecoveryGate       `json:"-"`
	BranchSHA    string             `json:"branch_sha,omitempty"`
	TaskID       string             `json:"task_id"`
	// RunID — идентификатор прогона: ключ строки журнала (журнал пишется после
	// последнего сохранения отчёта, поэтому JournalError в report.json не попадает).
	RunID string `json:"run_id,omitempty"`
	// EntryMode — вход продукта: "do" для fibe do; у fibe run поле отсутствует (omitempty).
	EntryMode string `json:"entry_mode,omitempty"`
	// PlanPaidCalls — вызовы планировщика до прогона (fibe do); у fibe run поле отсутствует.
	PlanPaidCalls int       `json:"plan_paid_calls,omitempty"`
	StartedAt     time.Time `json:"started_at,omitempty"`
	TaskClass     string    `json:"task_class,omitempty"`
	Status        Status    `json:"status"`
	Branch        string    `json:"branch,omitempty"`
	BranchCommits int       `json:"branch_commits,omitempty"`
	BaseSHA       string    `json:"base_sha,omitempty"`
	FrozenSHA     string    `json:"frozen_sha,omitempty"`
	Slider        Slider    `json:"slider"`
	MaxPaidCalls  int       `json:"max_paid_calls"`
	// Mode — действующие параметры режима (spec run-modes «Действующие
	// параметры видны в результатах»); в отчётах до add-gui поля нет.
	Mode     *config.Mode `json:"mode,omitempty"`
	GateMode gate.Mode    `json:"gate_mode"`
	GateCmd  string       `json:"gate_cmd"`
	// Toolchain — набор инструментов прогона («node (manifest package.json)»);
	// SetupSec — время его подготовки (swarm-any-language).
	Toolchain      string             `json:"toolchain,omitempty"`
	SetupSec       float64            `json:"setup_sec,omitempty"`
	GateTimeoutSec float64            `json:"gate_timeout_sec"`
	Stand          *stand.ProbeResult `json:"stand,omitempty"`
	// Sandbox — среда исполнения прогона (design add-sandbox §6): без песочницы
	// поле отсутствует; fibe select переносит его как есть.
	Sandbox *sandbox.Info `json:"sandbox,omitempty"`
	// LocalExecutor — исполнитель локального профиля прогона (cli или native);
	// по нему строка журнала знает исполнителя и без кандидатов (add-journal-executor).
	LocalExecutor string `json:"local_executor,omitempty"`
	// TestAuthor — шаг test_author (заполняется, если он выполнялся).
	TestAuthor *TestAuthorReport `json:"test_author,omitempty"`
	// Skills и SkillWarnings — внедрённые скиллы и их предупреждения
	// (без скиллов поля отсутствуют).
	Skills        []skills.Applied        `json:"skills,omitempty"`
	SkillWarnings []string                `json:"skill_warnings,omitempty"`
	Candidates    []swarm.CandidateResult `json:"candidates"`
	Repair        *swarm.CandidateResult  `json:"repair,omitempty"`
	// RepairError — текст ошибки repair(1) (без ошибки — поле отсутствует).
	RepairTimedOut bool                   `json:"repair_timed_out,omitempty"`
	RepairError    string                 `json:"repair_error,omitempty"`
	Probes         *selector.ProbeMatrix  `json:"probes,omitempty"`
	Judge          *selector.JudgeVerdict `json:"judge,omitempty"`
	// PaidPick — причина, по которой взят платный кандидат роя (без выбора поле отсутствует).
	PaidPick   PaidPick               `json:"paid_pick,omitempty"`
	Escalated  bool                   `json:"escalated,omitempty"`
	Escalation *swarm.CandidateResult `json:"escalation,omitempty"`
	// EscalationSkipped — причина, по которой escalate(1) не запускался: все
	// кандидаты отклонены из-за файла под фильтром git (без причины поле
	// отсутствует, design untrusted-repo-edges §4).
	EscalationSkipped string `json:"escalation_skipped,omitempty"`
	AuthorFamily      string `json:"author_family,omitempty"`
	AdvisoryCritic    string `json:"advisory_critic,omitempty"`
	// Reviews — записи ревьюеров-советников в порядке конфига (advisory-reviewers);
	// без ревьюеров и без победителя поле отсутствует.
	Reviews        []review.Review `json:"reviews,omitempty"`
	WinnerIndex    int             `json:"winner_index,omitempty"`
	PaidCalls      int             `json:"paid_calls"`
	LocalInTokens  int             `json:"local_in_tokens"`
	LocalOutTokens int             `json:"local_out_tokens"`
	// Usage — счёт вызовов и токенов прогона по полосам на момент записи отчёта
	// (cli-run «Счёт прогона в событиях и отчёте»); у отчётов без счёта поля нет.
	Usage *Usage `json:"usage,omitempty"`
	// UsageError — явное сообщение о сбое записи журнала попыток (complete-token-accounting).
	UsageError string `json:"usage_error,omitempty"`
	// UsageDetail — детализация учёта попыток прогона; у отчётов и прогонов
	// без записей попыток поля нет (старые отчёты читаются без него).
	UsageDetail *UsageDetail `json:"usage_detail,omitempty"`
	WallSeconds float64      `json:"wall_sec"`
	RunDir      string       `json:"run_dir"`
	// ArtifactSHA256 — SHA-256 (hex) содержимого, которое прогон пишет в файлы каталога
	// прогона, читаемые fibe select: task.md, c<N>.patch, repair1.patch.
	ArtifactSHA256 map[string]string `json:"artifact_sha256,omitempty"`
	Error          string            `json:"error,omitempty"`
	// JournalError — причина сбоя записи в журнал (в report.json не попадает:
	// журнал пишется после последнего сохранения отчёта).
	JournalError string `json:"journal_error,omitempty"`
	// JudgeUnavailable — текст отказа судьи при статусе JUDGE_UNAVAILABLE.
	JudgeUnavailable string `json:"judge_unavailable,omitempty"`
	// ProbesUnavailable — текст отказа probe_author: прогон продолжается без зондов.
	ProbesUnavailable string `json:"probes_unavailable,omitempty"`
	// BaseCheckOutput — конец вывода гейта на красной базе, когда красноту не
	// дали ни --frozen-tests, ни test_author (swarm-subprojects).
	BaseCheckOutput string `json:"base_check_output,omitempty"`
}

// TestAuthorReport — шаг test_author в отчёте прогона.
type TestAuthorReport struct {
	Errors    []testauthor.Diagnostic `json:"errors,omitempty"`
	Rechecked bool                    `json:"rechecked,omitempty"`
	Files     []string                `json:"files,omitempty"` // файлы принятой попытки
	Attempts  []testauthor.Attempt    `json:"attempts"`
}

// testAuthorProfiles строит список попыток test_author по ползунку (дизайн §5.8):
// дешёвая полоса — только локальная модель, равновесная — локальная, затем платная,
// качественная — только платная. Номер попытки — её позиция в списке, начиная с 1.
func testAuthorProfiles(slider Slider, local, paid config.Profile) []config.Profile {
	switch slider {
	case SliderCheap:
		return []config.Profile{local}
	case SliderQuality:
		return []config.Profile{paid}
	default:
		return []config.Profile{local, paid}
	}
}

// Engine объединяет зависимости через явный ручной DI (композиционный корень).
type Engine struct {
	exec          executor.Executor
	prober        StandProber
	journal       Journal
	worktreeLocks *gitx.WorktreeLocks
}

// NewEngine создаёт Engine с явной передачей зависимостей.
func NewEngine(exec executor.Executor, prober StandProber) *Engine {
	if exec == nil {
		// По умолчанию исполнитель выбирается полем профиля Profile.Executor (design §12).
		exec = DefaultExecutor(nil, "")
	}
	if prober == nil {
		prober = stand.NewClient(nil)
	}
	return &Engine{exec: exec, prober: prober, worktreeLocks: gitx.NewWorktreeLocks()}
}

// WithWorktreeLocks задаёт общий реестр мьютексов команд git worktree для Engine;
// l == nil сохраняет текущий реестр. Возвращает сам Engine.
func (e *Engine) WithWorktreeLocks(l *gitx.WorktreeLocks) *Engine {
	if l != nil {
		e.worktreeLocks = l
	}
	return e
}

// WorktreeLocks возвращает общий реестр мьютексов команд git worktree Engine.
func (e *Engine) WorktreeLocks() *gitx.WorktreeLocks { return e.worktreeLocks }

// frozenTestsNote — приписка к тексту задачи для модели (не сообщение пользователю).
const frozenTestsNote = "\n\nFrozen tests of the task (written by test_author, they must not be changed): "

// RunTask выполняет полный цикл fibe run:
// preflight стенда -> валидация Cross-Family -> frozenBase + RED гейт -> best_of_n ->
// селектор (зонды + judge) -> repair(1) при необходимости -> ветка fibe/<id> + артефакты.
// Прогресс сообщается типизированными событиями через spec.OnEvent; task_done эмитится
// на каждом возврате после создания отчёта (в том числе на ошибке).
func (e *Engine) RunTask(ctx context.Context, spec RunSpec) (*RunReport, error) {
	// Класс проверяется первым: ни опроса стенда, ни git, ни журнала при неизвестном классе.
	if err := store.ValidateClass(spec.Class); err != nil {
		return nil, fmt.Errorf("fibe run: %w", err)
	}
	// Исполнитель проверяется до стенда, git и журнала: неизвестное значение не запускает прогон.
	if spec.ExecutorOverride != "" && spec.ExecutorOverride != config.ExecutorCLI && spec.ExecutorOverride != config.ExecutorNative {
		return nil, fmt.Errorf("fibe run: unknown executor %q", spec.ExecutorOverride)
	}
	if spec.RepoRoot == "" {
		return nil, errors.New("RepoRoot is required")
	}
	if strings.TrimSpace(spec.TaskPrompt) == "" {
		return nil, errors.New("task text (--spec) is empty")
	}
	if spec.TaskID == "" {
		spec.TaskID = fmt.Sprintf("t-%s", time.Now().Format("20060102-150405"))
	}
	if err := ValidateTaskID(spec.TaskID); err != nil {
		return nil, fmt.Errorf("fibe run: %w", err)
	}
	if spec.Slider == "" {
		spec.Slider = SliderBalanced
	}
	if spec.GateMode == "" {
		spec.GateMode = gate.ModeRedGreen
	}
	// Число кандидатов, потолок и зонды — из режима (add-gui, design §9);
	// флаги -n и --probes сильнее режима.
	mode, err := spec.Config.Mode(string(spec.Slider))
	if err != nil {
		return nil, fmt.Errorf("fibe run: %w", err)
	}
	if spec.N <= 0 {
		spec.N = mode.Candidates
	}
	mode.Candidates = spec.N
	if spec.MaxPaidCalls <= 0 {
		// Потолок fibe run — потолок режима без планировщика; у cheap — 0,
		// платные вызовы запрещены.
		spec.MaxPaidCalls = mode.RunCeiling()
	}
	if mode.Probes == config.ProbesAlways {
		spec.ForceProbes = true
	}
	if spec.ForceProbes && spec.Slider != SliderCheap {
		mode.Probes = config.ProbesAlways
	}
	if spec.SkipReviewers {
		mode.Reviewers = nil
	}
	spec.mode = mode
	spec.GateTimeout = ResolveGateTimeout(spec.GateTimeout, spec.Config)
	if spec.AgentTimeout <= 0 {
		spec.AgentTimeout = 20 * time.Minute
	}

	// Проверка песочницы — после нормализации и до опроса стенда, git, скиллов
	// и исполнителя: отказ не тратит ничего и не оставляет следов прогона.
	if spec.Sandbox != nil {
		if err := CheckSandbox(ctx, spec.Sandbox, spec.Config); err != nil {
			return nil, fmt.Errorf("fibe run: sandbox: %w", err)
		}
	}

	// Подготовка скиллов — после нормализации и до любых действий: при ошибке
	// (в том числе неизвестное имя --skill) прогон не начинается вовсе.
	if err := prepareSkills(ctx, &spec); err != nil {
		return nil, fmt.Errorf("fibe run: %w", err)
	}
	// Набор инструментов и гейт по умолчанию — после проверки скиллов, до
	// рабочих копий и расхода токенов (спека project-toolchain «Рой доступен по набору»).
	if err := resolveToolchain(ctx, &spec); err != nil {
		return nil, fmt.Errorf("fibe run: %w", err)
	}

	em := newEmitter(spec.OnEvent, spec.TaskID)
	em.seedPaid(spec.PlanPaidCalls)
	if spec.PlanUsage != nil {
		em.seedUsage(*spec.PlanUsage)
		if spec.PlanUsageDetail != nil {
			em.seedUsageDetail(*spec.PlanUsageDetail)
		}
	}
	// Устойчивый журнал попыток прогона (complete-token-accounting, tasks 1.5):
	// состояние попытки пишется до публикации прогресса; восстановление
	// осиротевших попыток идемпотентно; ошибки записи сообщаются явно.
	// fibe do продолжает журнал своего планировщика; fibe run — новая задача.
	if spec.EntryMode == "do" {
		em.journal(filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID))
	} else {
		em.freshJournal(filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID))
	}
	em.session = scheduler.From(ctx)
	em.timing = timing.From(ctx)
	if em.timing == nil {
		ctx, em.timing = timing.New(ctx, nil, spec.OnTiming)
		em.timing.EnableLog(filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID))
	}
	defer em.timing.Close()
	report, err := e.runTask(ctx, spec, em)
	if report != nil {
		// Строка журнала пишется при любом непустом отчёте, до task_done;
		// сбой журнала не меняет исход прогона.
		e.recordJournal(ctx, report, spec.RepoRoot)
		reason := ""
		switch {
		case err != nil:
			reason = err.Error()
		case report.RepairTimedOut:
			reason = report.RepairError
		case report.Status == StatusJudgeUnavailable:
			// Штатный исход без ошибки: task_done несёт причину отказа судьи (design §1).
			reason = report.JudgeUnavailable
		default:
			reason = report.Error
		}
		em.taskDone(report.Status, reason)
	}
	return report, err
}

// runTask выполняет прогон после нормализации spec и создаёт отчёт после предполётной проверки.
func (e *Engine) runTask(ctx context.Context, spec RunSpec, em *emitter) (*RunReport, error) {
	if err := interruptCheck(ctx); err != nil {
		return nil, err
	}
	t0 := time.Now()
	em.start(StagePreflight)

	localProf, paidProf, err := resolveProfiles(spec.Config, spec.Slider)
	if err != nil {
		return nil, err
	}
	// Судья — профиль judge режима (design §8); у cheap судьи нет.
	var judgeProf config.Profile
	if spec.Slider != SliderCheap {
		judgeProf, err = judgeProfile(spec.Config, spec.Slider)
		if err != nil {
			return nil, err
		}
	}
	// Переопределение исполнителя действует только на локальную полосу;
	// всё, что строится из localProf, получает его без отдельных правок.
	if spec.ExecutorOverride != "" {
		localProf.Executor = spec.ExecutorOverride
	}

	// 1. Автоопределение активной модели локального стенда.
	var probeRes *stand.ProbeResult
	optimalJobs := localProf.OptimalJobs
	if localProf.Kind == config.KindLocalStand {
		observe := scheduler.From(ctx).Probe(localProf)
		probeRes, err = e.prober.Probe(ctx, localProf)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("run interrupted: %w", ctxErr)
			}
			// Текст ошибки прежний: ErrStandUnavailable уже содержит префикс.
			return nil, fmt.Errorf("%w: %w", ErrStandUnavailable, err)
		}
		observe(probeRes.ModelID)
		localProf.Model = probeRes.ModelID
		if probeRes.Family != "" {
			localProf.Family = probeRes.Family
		}
		optimalJobs = probeRes.OptimalJobs
	}
	if err := interruptCheck(ctx); err != nil {
		return nil, err
	}
	if optimalJobs <= 0 {
		optimalJobs = 1
	}

	// 2. Валидация Cross-Family Rule ДО создания worktree и расхода токенов:
	// платный профиль пишет зонды, судья проверяет код кандидатов (design §8).
	if spec.Slider != SliderCheap {
		if err := swarm.ValidateCrossFamily(localProf.Family, judgeProf.Family, "judge"); err != nil {
			return nil, err
		}
		if err := swarm.ValidateCrossFamily(localProf.Family, paidProf.Family, "probe_author"); err != nil {
			return nil, err
		}
	}

	repo := gitx.NewRepoShared(spec.RepoRoot, e.WorktreeLocks())
	tc := spec.Toolchain
	repo.IsTest = tc.IsTest
	baseSHA, frozenSHA, err := repo.PrepareFrozenBase(ctx, spec.TaskID, spec.BaseRef, spec.FrozenTests)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("run interrupted: %w", ctxErr)
		}
		return nil, fmt.Errorf("prepare frozenBase: %w", err)
	}
	if err := interruptCheck(ctx); err != nil {
		return nil, err
	}

	// 3. Предполётная проверка гейта (RED для red_green, GREEN для regression) и SHA-256 манифест.
	preCtx, finishPrepare := timing.Begin(ctx, "workspace")
	preWS, err := repo.CreateWorkspace(preCtx, gitx.WorkspaceOptions{
		TaskID:           spec.TaskID,
		Name:             "preflight",
		BaseCommit:       frozenSHA,
		IsolatedSnapshot: spec.IsolatedSnapshot,
	})
	finishPrepare(timing.Result(ctx, err))
	if err != nil {
		return nil, fmt.Errorf("create preflight worktree: %w", err)
	}
	manifest, mErr := gate.BuildManifestFor(preWS.Path, spec.FrozenTests, tc.IsTest, tc.Deps)
	if mErr != nil {
		_ = preWS.Cleanup(context.Background())
		return nil, fmt.Errorf("build SHA-256 manifest: %w", mErr)
	}
	// Подготовка набора — один раз в копии базы (design swarm-any-language §3):
	// копия живёт до конца прогона, из неё клонируются зависимости.
	if len(tc.Deps) > 0 {
		if err := checkDepsIgnored(ctx, preWS.Path, tc.Deps); err != nil {
			_ = preWS.Cleanup(context.Background())
			return nil, err
		}
	}
	var setupDur time.Duration
	if tc.Setup != "" {
		d, sErr := executor.ProjectCommand(ctx, tc.Serial, func() (time.Duration, error) {
			setupCtx, finishSetup := timing.Begin(ctx, "setup")
			d, sErr := runSetup(setupCtx, spec.Sandbox, preWS.Path, tc.Setup, spec.GateTimeout)
			finishSetup(timing.Result(ctx, sErr))
			return d, sErr
		})
		setupDur = d
		if sErr != nil {
			_ = preWS.Cleanup(context.Background())
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, fmt.Errorf("run interrupted: %w", ctxErr)
			}
			return nil, sErr
		}
	}
	keepBase := len(tc.Deps) > 0
	if keepBase {
		basePath := preWS.Path
		repo.PrepareDeps = func(ctx context.Context, dir string) error {
			return cloneDeps(ctx, basePath, dir, tc.Deps)
		}
		defer func() { _ = preWS.Cleanup(context.Background()) }()
	}
	// Зелёная база в red_green без --frozen-tests — не ошибка, а условие шага
	// test_author; с --frozen-tests откат как раньше: тест человека не воспроизводит задачу.
	needTestAuthor := false
	baseRes, pErr := executor.ProjectCommand(ctx, tc.Serial, func() (gate.Result, error) {
		baseCtx, finishBase := timing.Begin(ctx, "base_gate")
		baseRes, pErr := gate.PreflightIn(baseCtx, spec.Sandbox, preWS.Path, spec.GateMode, spec.GateCmd, spec.GateTimeout)
		finishBase(timing.Completed(ctx, pErr, baseRes.TimedOut, false))
		return baseRes, pErr
	})
	if pErr != nil {
		if !keepBase {
			_ = preWS.Cleanup(context.Background())
		}
		if !errors.Is(pErr, gate.ErrBaseGreen) || len(spec.FrozenTests) != 0 {
			return nil, fmt.Errorf("preflight gate check: %w", pErr)
		}
		needTestAuthor = true
	}
	if !keepBase {
		_ = preWS.Cleanup(context.Background())
	}
	// checkDur — самая долгая проверка базы: с тестами автора она может упасть на сборке сразу.
	checkDur := baseRes.Duration

	if err := interruptCheck(ctx); err != nil {
		return nil, err
	}

	report := &RunReport{
		RecoveryGate:    RecoveryGate{Dir: tc.Dir, Setup: tc.Setup, Deps: tc.Deps, Tests: tc.Tests, Isolated: spec.IsolatedSnapshot},
		TaskID:          spec.TaskID,
		RunID:           newRunID(),
		EntryMode:       spec.EntryMode,
		PlanPaidCalls:   spec.PlanPaidCalls,
		StartedAt:       t0.UTC(),
		TaskClass:       spec.Class,
		Status:          StatusNeedsHuman,
		Slider:          spec.Slider,
		GateMode:        spec.GateMode,
		GateCmd:         spec.GateCmd,
		GateTimeoutSec:  spec.GateTimeout.Seconds(),
		Toolchain:       tc.Describe(),
		SetupSec:        setupDur.Seconds(),
		BaseCheckOutput: baseCheckOutput(spec, baseRes, pErr),
		Stand:           probeRes,
		LocalExecutor:   localProf.ExecutorName(),
		Skills:          spec.appliedSkills,
		SkillWarnings:   spec.skillWarnings,
		RunDir:          filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID),
		BaseSHA:         baseSHA,
		FrozenSHA:       frozenSHA,
		MaxPaidCalls:    spec.MaxPaidCalls,
		Mode:            &spec.mode,
	}
	if spec.Sandbox != nil {
		info := spec.Sandbox.Info()
		report.Sandbox = &info
	}

	// Текст задачи пишем в каталог прогона сразу, чтобы пережить падение посреди прогона
	// и обеспечить повторный выбор fibe select.
	if mkErr := os.MkdirAll(report.RunDir, 0o755); mkErr == nil {
		// Сбой записи task.md остаётся «по возможности»: устаревший файл прошлого прогона
		// удаляется, чтобы fibe select без --spec не отдал судье чужой текст задачи.
		_ = writeOrRemove(filepath.Join(report.RunDir, "task.md"), []byte(spec.TaskPrompt))
		// plan.json (fibe do): копия исполненного плана в каталоге прогона; пишется
		// по возможности — сбой записи не меняет исход прогона, как у прочих
		// необязательных файлов. Сумма в artifact_sha256 не ставится: fibe select его не читает.
		if spec.Plan != nil {
			if raw, pErr := json.MarshalIndent(spec.Plan, "", "  "); pErr == nil {
				_ = writeOrRemove(filepath.Join(report.RunDir, "plan.json"), raw)
			}
		}
	}
	// Сумма task.md ставится в момент записи файла и не зависит от результата записи:
	// она описывает текст задачи этого прогона, а не состояние диска.
	report.setArtifactSum("task.md", []byte(spec.TaskPrompt))

	// 3.5 Шаг test_author: пишущий тест до роя, если база зелёная и --frozen-tests не заданы.
	author := authorStep{e, repo, em, spec, report, localProf, paidProf}
	stopAuthor := func(reason string, err error) (*RunReport, error) {
		if ctx.Err() != nil {
			return interruptedReport(em, report, ctx.Err(), t0)
		}
		if err != nil {
			err = fmt.Errorf("test_author step: %w", err)
			report.Error = err.Error()
		} else {
			report.Error = "test_author: " + reason
		}
		report.WallSeconds = time.Since(t0).Seconds()
		return report, saveStamped(em, saveArtifacts, report, err)
	}
	var accepted testauthor.Attempt
	if needTestAuthor {
		report.TestAuthor = &TestAuthorReport{Attempts: []testauthor.Attempt{}}
		var reason string
		accepted, reason, err = author.create(ctx)
		if err != nil || !accepted.Accepted {
			return stopAuthor(reason, err)
		}
		checkDur = max(checkDur, accepted.GateDuration)
		frozenSHA = accepted.CommitSHA
		report.TestAuthor.Files = accepted.Files
		spec.TaskPrompt += frozenTestsNote + strings.Join(accepted.Files, ", ")
		manifest, err = author.freeze(ctx, frozenSHA)
		if err != nil {
			return stopAuthor("", err)
		}
		// task.md перезаписывается дополненным текстом: fibe select без --spec
		// отдаст судье текст с путями замороженных тестов. Сумма task.md обновляется
		// в момент записи, независимо от результата записи.
		_ = writeOrRemove(filepath.Join(report.RunDir, "task.md"), []byte(spec.TaskPrompt))
		report.setArtifactSum("task.md", []byte(spec.TaskPrompt))
		if ctxErr := ctx.Err(); ctxErr != nil {
			return interruptedReport(em, report, ctxErr, t0)
		}
	}

	// 4. Прогон роя best_of_n.
	source := "stand"
	if probeRes != nil {
		source = probeRes.JobsSource
	}
	em.timing.Pool(localProf.Name, localProf.Model, source, optimalJobs, spec.N)
	swarmOpts := swarm.BestOfNOptions{
		TaskID:           spec.TaskID,
		TaskPrompt:       spec.TaskPrompt,
		FrozenBase:       frozenSHA,
		Manifest:         manifest,
		GateMode:         spec.GateMode,
		GateCmd:          spec.GateCmd,
		GateTimeout:      spec.GateTimeout,
		LocalProfile:     spec.mode.ForRole("candidate", localProf),
		N:                spec.N,
		OptimalJobs:      optimalJobs,
		AgentTimeout:     spec.AgentTimeout,
		IsolatedSnapshot: spec.IsolatedSnapshot,
		Skills:           spec.skillCatalog,
		Sandbox:          spec.Sandbox,
		Toolchain:        tc,
		CheckDuration:    checkDur,
		OnCandidateStart: em.candStart,
		OnCandidateGate:  em.candGate,
		OnCandidateDone:  func(c swarm.CandidateResult) { em.candDone(c) },
		OnExecResult:     em.candTokens,
		OnProgress:       em.progress(RoleCandidate),
		UsageSink:        em.usageSink(),
	}
	if spec.Slider == SliderQuality && report.PaidCalls < spec.MaxPaidCalls {
		p := spec.mode.ForRole("paid_candidate", paidProf)
		swarmOpts.ExtraPaidProfile = &p
		swarmOpts.OnCandidateStart = func(index int, lens swarm.Lens, profile config.Profile) {
			if index == spec.N+1 {
				em.spend(&report.PaidCalls)
			}
			em.candStart(index, lens, profile)
		}
	}

	runner := swarm.NewRunner(repo, e.exec)
	em.start(StageSwarm)
	candidates, err := runner.RunBestOfN(ctx, swarmOpts)
	report.Candidates = candidates
	// Проверка отмены — первая: до классификации ошибки роя и до любых новых шагов.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return interruptedReport(em, report, ctxErr, t0)
	}
	for _, c := range candidates {
		if c.Lane != config.LanePaid {
			report.LocalInTokens += c.InputTokens
			report.LocalOutTokens += c.OutputTokens
		}
	}
	if err != nil {
		report.Error = err.Error()
		report.WallSeconds = time.Since(t0).Seconds()
		return report, saveStamped(em, saveArtifacts, report, err)
	}

	paidFix := false
	if needTestAuthor && tc.GoSyntax {
		reason, err := author.correct(ctx, runner, &swarmOpts, accepted)
		if reason != "" || err != nil || ctx.Err() != nil {
			return stopAuthor(reason, err)
		}
		candidates = report.Candidates
		frozenSHA = report.FrozenSHA
		manifest = swarmOpts.Manifest
		last := report.TestAuthor.Attempts[len(report.TestAuthor.Attempts)-1]
		paidFix = last.Fix && last.Lane == config.LanePaid
	}
	// 5. Отбор победителя (+ слепые зонды + judge) и при необходимости repair(1).
	// Платные роли видят только патчи семейства локального автора (Cross-Family);
	// report.Candidates — полный список.
	local := localCandidates(candidates, localProf.Family)
	groups := selector.Deduplicate(local)
	var verdict *selector.JudgeVerdict
	var probes *selector.ProbeMatrix

	if len(groups) > 0 {
		if spec.Slider == SliderCheap {
			verdict, err = selector.SelectCheap(candidates)
			if err != nil {
				report.Error = err.Error()
				report.WallSeconds = time.Since(t0).Seconds()
				return report, saveStamped(em, saveArtifacts, report, err)
			}
		} else {
			greenList := make([]swarm.CandidateResult, 0, len(groups))
			for _, g := range groups {
				greenList = append(greenList, g.Representative)
			}
			runProbes := selector.ShouldRunProbes(string(spec.Slider), spec.ForceProbes, greenList)
			if runProbes && !tc.Probes {
				// Зонды пишутся и запускаются только как тесты Go в корне
				// (swarm-any-language, решение 5; swarm-subprojects, решение 6):
				// выбор идёт без матрицы, платный вызов не тратится.
				report.ProbesUnavailable = ProbesOnlyGo
				if tc.Dir != "" && tc.GoSyntax {
					report.ProbesUnavailable = ProbesNotInSubproject
				}
				runProbes = false
			}
			if runProbes && paidFix && spec.MaxPaidCalls-report.PaidCalls <= 1 {
				report.ProbesUnavailable = "last paid call reserved for the judge after test correction"
				runProbes = false
			}
			if runProbes && report.PaidCalls < spec.MaxPaidCalls {
				em.startAgent(StageProbes, paidProf)
				probes, err = selector.RunBlindProbes(ctx, repo, e.exec, selector.ProbeOptions{
					OnStart:      func() { em.spend(&report.PaidCalls) },
					Toolchain:    tc,
					TaskID:       spec.TaskID,
					TaskPrompt:   spec.TaskPrompt,
					FrozenBase:   frozenSHA,
					AuthorFamily: localProf.Family,
					ProbeProfile: spec.mode.ForRole("probe_author", paidProf),
					Groups:       groups,
					Timeout:      spec.AgentTimeout,
					GateTimeout:  spec.GateTimeout,
					Sandbox:      spec.Sandbox,
					OnExecResult: em.execTokens(),
					UsageSink:    em.usageSink(),
				})

				if probes != nil {
					em.usage(StageProbes, probes.ExecResult.InputTokens, probes.ExecResult.OutputTokens)
				}
				if ctxErr := ctx.Err(); ctxErr != nil {
					return interruptedReport(em, report, ctxErr, t0)
				}
				if err != nil {
					// Любая ошибка шага зондов (отказ probe_author, сбор или оценка его ответа)
					// деградирует до выбора без зондов: прогон продолжается вызовом судьи.
					report.ProbesUnavailable = err.Error()
					probes = nil
				} else {
					report.Probes = probes
				}
			}

			if report.PaidCalls < spec.MaxPaidCalls {
				em.startAgent(StageJudge, judgeProf)
				verdict, err = selector.Judge(ctx, repo, e.exec, selector.JudgeOptions{
					TaskID:       spec.TaskID,
					TaskPrompt:   spec.TaskPrompt,
					FrozenBase:   frozenSHA,
					AuthorFamily: localProf.Family,
					JudgeProfile: judgeProf,
					Groups:       groups,
					Probes:       probes,
					Timeout:      spec.AgentTimeout,
					Sandbox:      spec.Sandbox,
					OnExecResult: em.execTokens(),
					UsageSink:    em.usageSink(),
				})
				em.spend(&report.PaidCalls)
				em.judgeUsage(verdict)
				if ctxErr := ctx.Err(); ctxErr != nil {
					return interruptedReport(em, report, ctxErr, t0)
				}
				if err != nil {
					if errors.Is(err, selector.ErrAgentUnavailable) {
						// Недоступность судьи — штатный исход: патчи сохранены, выбор допрогонит fibe select.
						return e.judgeUnavailable(em, report, err, t0)
					}
					report.Error = err.Error()
					report.WallSeconds = time.Since(t0).Seconds()
					return report, saveStamped(em, saveArtifacts, report, err)
				}
				// Вердикт судьи роя попадает в отчёт сразу: при отказе, ошибке или
				// прерывании на шаге repair он не теряется (его заменит только
				// вердикт судьи repair-кандидата, --cheap или итог эскалации).
				report.Judge = verdict
			}
		}
	}

	// 5.5 Платный кандидат роя (--quality) — готовая эскалация: если ни один локальный
	// не принят, зелёный платный берётся без repair(1) и нового платного вызова.
	if !winnerAccepted(verdict) {
		if paid, ok := greenPaidCandidate(candidates, localProf.Family); ok {
			// Причина — до подмены вердикта (design §2).
			reason, summary := paidPick(len(groups), verdict)
			report.PaidPick = reason
			verdict = &selector.JudgeVerdict{
				Verdict:     "winner",
				WinnerLabel: "P",
				WinnerIndex: paid.Index,
				Summary:     summary,
			}
			report.Judge = verdict
			// Бесплатный кросс-семейный критик-консультант (ModeReadOnly, без veto).
			if swarm.ValidateCrossFamily(paidProf.Family, localProf.Family, "advisory_critic") == nil {
				report.AdvisoryCritic = runAdvisoryCritic(ctx, repo, e.exec, localProf, spec.TaskID, frozenSHA, paid.Patch, spec.AgentTimeout, spec.IsolatedSnapshot, spec.Sandbox, em)
				if ctxErr := ctx.Err(); ctxErr != nil {
					return interruptedReport(em, report, ctxErr, t0)
				}
			}
		}
	}

	// 6. Локальный дожим repair(1), если 0 зелёных ИЛИ judge вернул all_incomplete;
	// платный кандидат принят — дожим не нужен.
	needRepair := !winnerAccepted(verdict) && (len(groups) == 0 || (verdict != nil && verdict.Verdict == "all_incomplete"))
	if needRepair {
		// Затравка — только из локальных кандидатов: платный патч дожиму не передаётся.
		seedPatch, feedback := buildRepairInput(local, verdict)
		em.startAgent(StageRepair, localProf)
		repairBase := swarmOpts
		if localProf.Lane != config.LanePaid {
			repairBase.OnExecutorStart = em.startFreeCall
		}
		repairBase.OnProgress = em.progress(RoleRepair)
		timeout := ResolveRepairTimeout(spec.RepairTimeout, spec.Config)
		rc, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		expired := func() (*RunReport, error) {
			if ctx.Err() != nil {
				return interruptedReport(em, report, ctx.Err(), t0)
			}
			report.RepairTimedOut = true
			report.RepairError = "repair timed out after " + timeout.String()
			report.Status = StatusNeedsHuman
			report.WallSeconds = time.Since(t0).Seconds()
			return report, saveStamped(em, saveArtifacts, report, nil)
		}
		rep, rErr := repairCall(rc, func() (swarm.CandidateResult, error) {
			return runner.RunRepair(rc, swarm.RepairOptions{
				Base:      repairBase,
				SeedPatch: seedPatch,
				Feedback:  feedback,
			})
		})
		if rc.Err() != nil {
			return expired()
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return interruptedReport(em, report, ctxErr, t0)
		}
		if rErr == nil {
			em.candDone(rep)
			report.Repair = &rep
			report.LocalInTokens += rep.InputTokens
			report.LocalOutTokens += rep.OutputTokens
			if rep.GatePassed && rep.DQ == "" {
				if spec.Slider == SliderCheap {
					verdict = &selector.JudgeVerdict{
						Verdict:     "winner",
						WinnerLabel: "R",
						WinnerIndex: rep.Index,
						Unjudged:    true,
						Summary:     "--cheap mode (UNJUDGED): repair(1) passed the gate",
					}
				} else if report.PaidCalls < spec.MaxPaidCalls {
					repGroups := []selector.UniqueGroup{{Label: "A", Representative: rep, MemberIndices: []int{rep.Index}}}
					em.startAgent(StageJudge, judgeProf)
					verdict, err = repairCall(rc, func() (*selector.JudgeVerdict, error) {
						return selector.Judge(rc, repo, e.exec, selector.JudgeOptions{
							TaskID:       spec.TaskID + "-repair",
							TaskPrompt:   spec.TaskPrompt,
							FrozenBase:   frozenSHA,
							AuthorFamily: localProf.Family,
							JudgeProfile: judgeProf,
							Groups:       repGroups,
							Timeout:      spec.AgentTimeout,
							Sandbox:      spec.Sandbox,
							OnExecResult: em.execTokens(),
							UsageSink:    em.usageSink(),
						})
					})
					em.spend(&report.PaidCalls)
					if rc.Err() != nil {
						return expired()
					}
					em.judgeUsage(verdict)
					if ctxErr := ctx.Err(); ctxErr != nil {
						return interruptedReport(em, report, ctxErr, t0)
					}
					if err != nil {
						if errors.Is(err, selector.ErrAgentUnavailable) {
							return e.judgeUnavailable(em, report, err, t0)
						}
						report.Error = err.Error()
						report.WallSeconds = time.Since(t0).Seconds()
						return report, saveStamped(em, saveArtifacts, report, err)
					}
				}
			}
		} else {
			// Ошибка repair(1) не прерывает прогон: фиксируем её в отчёте.
			report.RepairError = rErr.Error()
		}
	}

	report.Judge = verdict

	// 6.5 Платная эскалация escalate(1): только --balanced/--quality, ровно одна попытка,
	// если после best_of_n и repair(1) нет принятого победителя и бюджет PaidCalls позволяет.
	if spec.Slider != SliderCheap && !winnerAccepted(verdict) {
		if report.PaidCalls < spec.MaxPaidCalls && allFilterRefused(local, report.Repair) {
			// Платная эскалация беспредметна: изолированный снимок не снимает
			// дифф с файлов под фильтром git (design untrusted-repo-edges §4).
			report.EscalationSkipped = "every candidate changed a file under a git filter, which an isolated snapshot does not support"
		} else if report.PaidCalls < spec.MaxPaidCalls {
			_, feedback := buildRepairInput(candidates, verdict)
			em.startAgent(StageEscalate, paidProf)
			escBase := swarmOpts
			escBase.OnExecutorStart = func() { em.spend(&report.PaidCalls); report.Escalated = true }
			escBase.OnProgress = em.progress(RoleEscalate)
			esc, eErr := runner.RunEscalate(ctx, swarm.EscalateOptions{
				Base:        escBase,
				PaidProfile: spec.mode.ForRole("escalation", paidProf),
				Feedback:    feedback,
			})

			if ctxErr := ctx.Err(); ctxErr != nil {
				// Оплаченный патч не теряем: эскалация, вернувшаяся целиком в момент
				// сигнала, или эскалация с прерванным гейтом попадает в отчёт
				// (design §4); событие итога при прерывании не порождается.
				if eErr == nil || esc.GateInterrupted {
					report.Escalation = &esc
				}
				return interruptedReport(em, report, ctxErr, t0)
			}
			if eErr != nil {
				report.Error = eErr.Error()
				report.WallSeconds = time.Since(t0).Seconds()
				return report, saveStamped(em, saveArtifacts, report, fmt.Errorf("paid escalation escalate(1): %w", eErr))
			}
			em.candDone(esc)
			report.Escalation = &esc
			if esc.GatePassed && esc.DQ == "" {
				verdict = &selector.JudgeVerdict{
					Verdict:     "winner",
					WinnerLabel: "E",
					WinnerIndex: esc.Index,
					Summary:     "escalation escalate(1): paid model passed the gate",
				}
				report.Judge = verdict
				// Бесплатный кросс-семейный критик-консультант (ModeReadOnly, без veto).
				if swarm.ValidateCrossFamily(paidProf.Family, localProf.Family, "advisory_critic") == nil {
					report.AdvisoryCritic = runAdvisoryCritic(ctx, repo, e.exec, localProf, spec.TaskID, frozenSHA, esc.Patch, spec.AgentTimeout, spec.IsolatedSnapshot, spec.Sandbox, em)
					if ctxErr := ctx.Err(); ctxErr != nil {
						return interruptedReport(em, report, ctxErr, t0)
					}
				}
			}
		}
		// При исчерпании MaxPaidCalls эскалация не запускается: статус остаётся NEEDS_HUMAN.
	}

	// 7. Сборка результирующей ветки fibe/<task-id>, если выбран победитель.
	if verdict != nil && verdict.Verdict == "winner" && verdict.WinnerIndex > 0 {
		winner, ok := findCandidateByIndex(candidates, report.Repair, report.Escalation, verdict.WinnerIndex)
		if !ok {
			report.Error = fmt.Sprintf("winner candidate #%d not found", verdict.WinnerIndex)
		} else {
			keepProbes := true
			if spec.Config != nil {
				keepProbes = spec.Config.ShouldKeepProbes()
			}
			if spec.KeepProbes != nil {
				keepProbes = *spec.KeepProbes
			}
			var probeFiles map[string][]byte
			if keepProbes && probes != nil {
				probeFiles = probes.PassingFilesFor(winner.Index)
			}

			em.start(StageBranch)
			branch, commits, bErr := repo.CreateResultBranch(ctx, gitx.ResultBranchOptions{
				Published:   func(branch, sha string) { report.BranchSHA = sha },
				TaskID:      spec.TaskID,
				BaseCommit:  baseSHA,
				FrozenBase:  frozenSHA,
				WinnerPatch: winner.Patch,
				ProbeFiles:  probeFiles,
			})
			if ctxErr := ctx.Err(); ctxErr != nil {
				return interruptedReport(em, report, ctxErr, t0)
			}
			if bErr != nil {
				report.Error = bErr.Error()
				report.WallSeconds = time.Since(t0).Seconds()
				return report, saveStamped(em, saveArtifacts, report, bErr)
			}
			report.Branch = branch
			report.BranchCommits = commits
			report.WinnerIndex = winner.Index
			report.AuthorFamily = winner.Family
			if verdict.Unjudged {
				report.Status = StatusReadyForReviewUnjudged
			} else {
				report.Status = StatusReadyForReview
			}
			report.WallSeconds = time.Since(t0).Seconds()
			if err := e.reviewWinner(ctx, repo, report, em, reviewInput{
				names:            spec.mode.Reviewers,
				mode:             spec.mode,
				config:           spec.Config,
				taskPrompt:       spec.TaskPrompt,
				patch:            winner.Patch,
				agentTimeout:     spec.AgentTimeout,
				isolatedSnapshot: spec.IsolatedSnapshot,
				sandbox:          spec.Sandbox,
				save:             saveArtifacts,
			}); err != nil {
				return report, err
			}
		}
	}

	report.WallSeconds = time.Since(t0).Seconds()
	return report, saveStamped(em, saveArtifacts, report, nil)
}

// DoctorReport хранит результат проверки окружения и стенда (fibe doctor).
type DoctorReport struct {
	Stand  *stand.ProbeResult `json:"stand,omitempty"`
	Checks []DoctorCheck      `json:"checks"`
	OK     bool               `json:"ok"`
}

// DoctorCheck описывает результат одной проверки fibe doctor.
type DoctorCheck struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Details string `json:"details"`
}

// DoctorOptions — параметры DoctorWith (design add-sandbox §10).
type DoctorOptions struct {
	RepoRoot string
	Config   *config.Config
	GateCmd  string
	// GateTimeout — срок гейта до разрешения: ResolveGateTimeout положительный
	// срок не меняет, поэтому Doctor может передать уже разрешённый.
	GateTimeout time.Duration
	// Sandbox — среда исполнения гейта и объект проверки sandbox;
	// nil — машина пользователя, проверка sandbox не добавляется.
	Sandbox sandbox.Env
	// Cheap — проверить то, что нужно fibe run --cheap: со встроенным
	// исполнителем локального профиля claude не обязателен.
	Cheap bool
}

// Doctor проверяет наличие git/go/claude, доступность стенда /v1/models и запускаемость гейта
// на машине пользователя. Гейт запускается со сроком ResolveGateTimeout(gateTimeout, cfg) —
// тем же, что и fibe run; гейт, не уложившийся в срок, — неуспешная проверка: doctor
// проверяет запускаемость, а красный гейт, завершившийся сам, остаётся OK.
func (e *Engine) Doctor(ctx context.Context, repoRoot string, cfg *config.Config, gateCmd string, gateTimeout time.Duration) *DoctorReport {
	return e.DoctorWith(ctx, DoctorOptions{
		RepoRoot:    repoRoot,
		Config:      cfg,
		GateCmd:     gateCmd,
		GateTimeout: ResolveGateTimeout(gateTimeout, cfg),
	})
}

// DoctorWith выполняет те же проверки, что Doctor, в заданной среде: при заданной
// песочнице после проверки стенда добавляется проверка sandbox (готовность образа),
// и при её отказе гейт на машине пользователя не запускается. Гейт идёт через gate.RunIn.
func (e *Engine) DoctorWith(ctx context.Context, opts DoctorOptions) *DoctorReport {
	rep := &DoctorReport{OK: true}
	add := func(name string, ok bool, details string) {
		rep.Checks = append(rep.Checks, DoctorCheck{Name: name, OK: ok, Details: details})
		if !ok {
			rep.OK = false
		}
	}

	cfg := opts.Config
	// claude нужен, только пока локальный профиль не на встроенном исполнителе.
	// Локальный профиль — режима, который проверяется: cheap с --cheap,
	// иначе balanced (spec run-modes «Диагностика cheap»).
	slider := SliderBalanced
	if opts.Cheap {
		slider = SliderCheap
	}
	localName := ""
	if m, err := cfg.Mode(string(slider)); err == nil && cfg != nil {
		localName = m.Local
	}
	native := cfg != nil && cfg.Profiles[localName].ExecutorName() == config.ExecutorNative
	// Набор инструментов проекта (swarm-any-language): программа набора вместо
	// обязательного go; без каталога репозитория (или вне git) — прежняя проверка go.
	// Несколько подпроектов (swarm-subprojects) — набор есть у каждого:
	// проверяются программы всех встречающихся наборов.
	var tc *toolchain.Toolchain
	var tcErr error
	var projects []toolchain.Toolchain
	if opts.RepoRoot != "" && insideWorkTree(ctx, opts.RepoRoot) {
		t, err := toolchain.Resolve(ctx, opts.RepoRoot, cfg)
		var pe *toolchain.ProjectsError
		switch {
		case err == nil:
			tc = &t
		case errors.As(err, &pe):
			projects = pe.Projects
		default:
			tcErr = err
		}
	}
	bins := []string{"git", toolchainProgram(tc)}
	if len(projects) > 0 {
		bins = bins[:1]
		for i := range projects {
			if b := toolchainProgram(&projects[i]); !slices.Contains(bins, b) {
				bins = append(bins, b)
			}
		}
	}
	for _, bin := range append(bins, "claude") {
		path, err := exec.LookPath(bin)
		switch {
		case err == nil:
			add("cli:"+bin, true, path)
		case bin == "claude" && native && opts.Cheap:
			add("cli:"+bin, true, "not found in PATH; not needed for --cheap with the native executor")
		case bin == "claude" && native && doctorClaudeNotNeeded(cfg):
			add("cli:"+bin, true, "not found in PATH; not needed: no paid-lane role runs claude")
		case bin == "claude" && native:
			add("cli:"+bin, false, `not found in PATH; without it only "fibe run" and "fibe bench" with --cheap work (check that mode with "fibe doctor --cheap")`)
		default:
			add("cli:"+bin, false, "not found in PATH")
		}
	}

	// codex проверяется, когда его ведёт хотя бы одна платная роль (design §9);
	// модель не вызывается — только наличие и вход.
	if !opts.Cheap && cfg != nil {
		for _, m := range doctorRoles(cfg) {
			if m.TestAuthor == "" {
				continue
			}
			p, ok := cfg.Profiles[m.Orchestrator]
			if !ok || p.Kind == config.KindAPI {
				reason := "no orchestrator configured"
				if ok {
					reason = "API profiles cannot run swarm roles"
				}
				add(m.Name+":test_author", true, "warning: fallback unavailable: "+reason)
			}
		}
	}
	if progs := doctorCodexPrograms(cfg, opts.Cheap); len(progs) > 0 {
		ok := true
		details := make([]string, 0, len(progs))
		// Программу из чужого конфига с песочницей не запускают (add-sandbox §10).
		if opts.Sandbox != nil {
			if err := CheckRepoTrust(ctx, cfg); err != nil {
				ok, progs, details = false, nil, append(details, err.Error())
			}
		}
		for _, prog := range progs {
			path, err := codex.Find(prog)
			if err == nil {
				err = codex.Status(ctx, prog)
			}
			if err != nil {
				ok = false
				details = append(details, err.Error())
			} else {
				details = append(details, path)
			}
		}
		add("cli:codex", ok, strings.Join(details, ", "))
	}

	if tc != nil {
		add("toolchain", true, tc.Describe())
	} else if len(projects) > 0 {
		add("toolchain", true, toolchain.Summary(projects))
	} else if tcErr != nil {
		add("toolchain", false, tcErr.Error())
	}

	if cfg != nil && localName != "" {
		if prof, ok := cfg.Profiles[localName]; ok && prof.Kind == config.KindLocalStand {
			pRes, err := e.prober.Probe(ctx, prof)
			if err != nil {
				add("stand", false, err.Error())
			} else {
				rep.Stand = pRes
				detail := fmt.Sprintf("model=%s family=%s optimal_jobs=%d", pRes.ModelID, pRes.Family, pRes.OptimalJobs)
				if pRes.JobsSource != "" {
					detail += " source=" + pRes.JobsSource
				}
				if pRes.Warning != "" {
					detail += " (" + pRes.Warning + ")"
				}
				add("stand", true, detail)
			}
		}
	}

	// Проверка песочницы: при отказе гейт на машине пользователя не запускается —
	// с песочницей он всё равно пошёл бы в контейнер.
	sandboxOK := true
	if opts.Sandbox != nil {
		if err := CheckSandbox(ctx, opts.Sandbox, cfg); err != nil {
			sandboxOK = false
			add("sandbox", false, err.Error())
		} else {
			info := opts.Sandbox.Info()
			add("sandbox", true, fmt.Sprintf("runtime=%s image=%s", info.Runtime, info.Image))
		}
	}

	gateCmd := opts.GateCmd
	if gateCmd == "" && cfg != nil {
		gateCmd = cfg.GateCmd
	}
	if gateCmd != "" && opts.RepoRoot != "" && sandboxOK {
		// Повторное разрешение положительный срок не меняет: Doctor передаёт уже разрешённый.
		timeout := ResolveGateTimeout(opts.GateTimeout, cfg)
		gateDir := opts.RepoRoot
		if opts.Sandbox != nil {
			// С песочницей гейт идёт во временной рабочей копии HEAD, а не в каталоге
			// репозитория (design add-sandbox §10, §13): каталог команды — копия,
			// которую можно увести в карантин, и код гейта не читает .git/config
			// репозитория. Гейт проверяет коммит HEAD, а не незакоммиченные правки.
			ws, wErr := createDoctorWorkspace(ctx, opts.RepoRoot, e.WorktreeLocks())
			if wErr != nil {
				add("gate", false, fmt.Sprintf("sandboxed gate runs in a temporary working copy of HEAD: %v", wErr))
				return rep
			}
			defer func() { _ = ws.Cleanup(context.Background()) }()
			gateDir = ws.Path
		}
		gateEnv := opts.Sandbox
		if gateEnv == nil {
			// Без песочницы гейт идёт в самом репозитории пользователя:
			// его git и go.work выше каталога ему доступны (design workspace-boundaries §2).
			gateEnv = sandbox.Host{InPlace: true}
		}
		gRes, err := gate.RunIn(ctx, gateEnv, gateDir, gateCmd, timeout)
		switch {
		case err != nil:
			add("gate", false, err.Error())
		case gRes.TimedOut:
			add("gate", false, fmt.Sprintf("timed out after %s (dur=%s): raise --gate-timeout or gate_timeout_min", timeout, gRes.Duration.Round(time.Millisecond)))
		default:
			add("gate", true, fmt.Sprintf("runs (passed=%v exit=%d dur=%s timeout=%s)", gRes.Passed, gRes.ExitCode, gRes.Duration.Round(time.Millisecond), timeout))
		}
	}
	return rep
}

// doctorCodexPrograms — программы codex_sub среди действующих платных ролей
// (paid, планировщик, судья, ревьюеры balanced и quality; design §9). С
// --cheap платные роли не проверяются: fibe run --cheap их не зовёт.
func doctorCodexPrograms(cfg *config.Config, cheap bool) []string {
	if cfg == nil || cheap {
		return nil
	}
	var programs []string
	add := func(name string) {
		p, ok := cfg.Profiles[name]
		if !ok || p.Kind != config.KindCodexSub {
			return
		}
		if !slices.Contains(programs, p.Program) {
			programs = append(programs, p.Program)
		}
	}
	for _, m := range doctorRoles(cfg) {
		add(m.Paid)
		add(m.JudgeProfile())
		add(m.PlannerProfile())
		if m.TestAuthor != "" {
			add(m.TestAuthor)
			add(m.Orchestrator)
		}
		for _, r := range m.Reviewers {
			add(r)
		}
	}
	return programs
}

// doctorClaudeNotNeeded — все платные роли balanced и quality заданы и ни одна
// не запускает claude (spec stand-profiles «Все платные роли на ChatGPT»).
func doctorClaudeNotNeeded(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	roles := doctorRoles(cfg)
	if len(roles) == 0 {
		return false
	}
	runsClaude := func(name string) bool {
		p, ok := cfg.Profiles[name]
		if !ok {
			return false
		}
		switch p.Kind {
		case config.KindClaudeSub:
			return true
		case config.KindLocalStand:
			return p.ExecutorName() == config.ExecutorCLI && (p.Program == "" || filepath.Base(p.Program) == "claude")
		case config.KindCLITemplate:
			return p.Program == "" || strings.EqualFold(filepath.Base(p.Program), "claude")
		default:
			return false
		}
	}
	for _, m := range roles {
		if m.Paid == "" {
			return false // платной роли нет вовсе — прежняя проверка
		}
		names := []string{m.Paid, m.JudgeProfile(), m.PlannerProfile()}
		if m.TestAuthor != "" {
			names = append(names, m.TestAuthor, m.Orchestrator)
		}
		for _, role := range append(names, m.Reviewers...) {
			if runsClaude(role) {
				return false
			}
		}
	}
	return true
}

// doctorRoles — действующие параметры режимов balanced и quality.
func doctorRoles(cfg *config.Config) []config.Mode {
	var roles []config.Mode
	for _, name := range []string{config.ModeBalanced, config.ModeQuality} {
		m, err := cfg.Mode(name)
		if err != nil {
			continue
		}
		roles = append(roles, m)
	}
	return roles
}

// createDoctorWorkspace создаёт временную рабочую копию коммита HEAD для гейта
// doctor с песочницей (design add-sandbox §10): каталог команды — копия, которую
// можно увести в карантин. Не репозиторий или отсутствие коммита HEAD — ошибка,
// гейт при этом не запускается. locks — общий реестр мьютексов git worktree
// (NewRepoShared).
func createDoctorWorkspace(ctx context.Context, repoRoot string, locks *gitx.WorktreeLocks) (*gitx.Workspace, error) {
	repo := gitx.NewRepoShared(repoRoot, locks)
	head, err := repo.ResolveRef(ctx, "HEAD")
	if err != nil {
		return nil, err
	}
	suffix := make([]byte, 4)
	if _, rErr := crand.Read(suffix); rErr != nil {
		return nil, fmt.Errorf("generate quarantine task name: %w", rErr)
	}
	return repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{
		TaskID:     "doctor-" + hex.EncodeToString(suffix),
		Name:       "gate",
		BaseCommit: head,
	})
}

// attemptProgress — ход агента попытки test_author с номером attempt; nil —
// событий никто не ждёт.
func attemptProgress(em *emitter, attempt int) func(executor.AgentProgress) {
	fn := em.progress(RoleTestAuthor)
	if fn == nil {
		return nil
	}
	return func(p executor.AgentProgress) { fn(attempt, "", p) }
}

// resolveProfiles возвращает профили режима slider: кандидатов и платный
// (судья, зонды, платный кандидат, эскалация); у cheap платного нет.
func resolveProfiles(cfg *config.Config, slider Slider) (localProf, paidProf config.Profile, err error) {
	if cfg == nil || len(cfg.Profiles) == 0 {
		return config.Profile{}, config.Profile{}, errors.New("no profiles found in ~/.config/fibe/profiles.yaml or .fibe/profiles.yaml")
	}
	m, err := cfg.Mode(string(slider))
	if err != nil {
		return config.Profile{}, config.Profile{}, err
	}
	var ok bool
	localProf, ok = cfg.Profiles[m.Local]
	if !ok {
		return config.Profile{}, config.Profile{}, fmt.Errorf("local profile %q not found in the config", m.Local)
	}

	if slider == SliderCheap {
		return localProf, config.Profile{}, nil
	}
	paidProf, ok = cfg.Profiles[m.Paid]
	if !ok {
		return config.Profile{}, config.Profile{}, fmt.Errorf("paid profile %q for the judge not found in the config", m.Paid)
	}
	return localProf, paidProf, nil
}

// plannerProfile — профиль планировщика режима slider (planner, а без него —
// платный профиль режима): при любом ползунке, в платной полосе.
func plannerProfile(cfg *config.Config, slider Slider) (config.Profile, error) {
	if cfg == nil || len(cfg.Profiles) == 0 {
		return config.Profile{}, errors.New("no profiles found in ~/.config/fibe/profiles.yaml or .fibe/profiles.yaml")
	}
	m, err := cfg.Mode(string(slider))
	if err != nil {
		return config.Profile{}, err
	}
	p, ok := cfg.Profiles[m.PlannerProfile()]
	if !ok {
		return config.Profile{}, fmt.Errorf("planner profile %q not found in the config", m.PlannerProfile())
	}
	return m.ForRole("planner", p), nil
}

// judgeProfile — судья режима slider (judge, а без него — платный профиль режима);
// у cheap судьи нет: вызывающий не зовёт её для дешёвого ползунка.
func judgeProfile(cfg *config.Config, slider Slider) (config.Profile, error) {
	if cfg == nil || len(cfg.Profiles) == 0 {
		return config.Profile{}, errors.New("no profiles found in ~/.config/fibe/profiles.yaml or .fibe/profiles.yaml")
	}
	m, err := cfg.Mode(string(slider))
	if err != nil {
		return config.Profile{}, err
	}
	p, ok := cfg.Profiles[m.JudgeProfile()]
	if !ok {
		return config.Profile{}, fmt.Errorf("judge profile %q not found in the config", m.JudgeProfile())
	}
	return m.ForRole("judge", p), nil
}

// gateFailureHeader и allAttemptsFailedNote — тексты для модели (фидбек дожима).
const (
	gateFailureHeader     = "Output of the gate failure:\n"
	allAttemptsFailedNote = "All previous attempts failed the gate."
)

func buildRepairInput(candidates []swarm.CandidateResult, verdict *selector.JudgeVerdict) (seedPatch, feedback string) {
	if verdict != nil && verdict.Verdict == "all_incomplete" {
		feedback = verdict.AllDefectsSummary()
		for _, c := range candidates {
			if c.GatePassed && c.DQ == "" && strings.TrimSpace(c.Patch) != "" {
				seedPatch = c.Patch
				break
			}
		}
		return seedPatch, feedback
	}
	// Все кандидаты красные: берём вывод гейта первого не-DQ кандидата.
	for _, c := range candidates {
		if c.DQ == "" && strings.TrimSpace(c.GateOutput) != "" {
			seedPatch = c.Patch
			feedback = gateFailureHeader + c.GateOutput
			return seedPatch, feedback
		}
	}
	return "", allAttemptsFailedNote
}

// PaidPick — причина, по которой взят платный кандидат роя (--quality).
type PaidPick string

const (
	PaidPickNoGreen       PaidPick = "no_green"       // ни один локальный кандидат не прошёл гейт
	PaidPickJudgeRejected PaidPick = "judge_rejected" // судья вернул all_incomplete
	PaidPickNotJudged     PaidPick = "not_judged"     // бюджет платных вызовов кончился до судьи
)

// paidPick возвращает причину, по которой взят платный кандидат, и строку итога.
// Порядок проверок важен: отказ судьи приоритетнее пустых групп и кончившегося бюджета.
func paidPick(groups int, verdict *selector.JudgeVerdict) (PaidPick, string) {
	if verdict != nil && verdict.Verdict == "all_incomplete" {
		return PaidPickJudgeRejected, "the judge rejected every local candidate: took the paid candidate that passed the gate"
	}
	if groups == 0 {
		return PaidPickNoGreen, "no local candidate passed the gate: took the paid candidate that did"
	}
	return PaidPickNotJudged, "paid call budget ran out before the judge: took the paid candidate, green local candidates were not reviewed"
}

// sameFamily сравнивает семейства так же, как swarm.ValidateCrossFamily:
// без пробелов по краям и регистра.
func sameFamily(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// localCandidates — кандидаты семейства локального автора: только их код вправе проверять
// платные роли (Cross-Family). Полоса профиля в отборе не участвует.
func localCandidates(candidates []swarm.CandidateResult, authorFamily string) []swarm.CandidateResult {
	out := make([]swarm.CandidateResult, 0, len(candidates))
	for _, c := range candidates {
		if sameFamily(c.Family, authorFamily) {
			out = append(out, c)
		}
	}
	return out
}

// allFilterRefused — все локальные кандидаты отклонены из-за файла под фильтром
// git, и дожим, если он дал кандидата, тоже. Платный кандидат роя не участвует
// (design untrusted-repo-edges §4).
func allFilterRefused(local []swarm.CandidateResult, repair *swarm.CandidateResult) bool {
	if len(local) == 0 {
		return false
	}
	for _, c := range local {
		if !c.FilterRefused {
			return false
		}
	}
	return repair == nil || repair.FilterRefused
}

// greenPaidCandidate возвращает платного кандидата роя (не семейства локального автора),
// прошедшего гейт без дисквалификации.
func greenPaidCandidate(candidates []swarm.CandidateResult, authorFamily string) (swarm.CandidateResult, bool) {
	for _, c := range candidates {
		if !sameFamily(c.Family, authorFamily) && c.GatePassed && c.DQ == "" && strings.TrimSpace(c.Patch) != "" {
			return c, true
		}
	}
	return swarm.CandidateResult{}, false
}

func findCandidateByIndex(candidates []swarm.CandidateResult, repair, escalation *swarm.CandidateResult, idx int) (swarm.CandidateResult, bool) {
	if repair != nil && repair.Index == idx {
		return *repair, true
	}
	if escalation != nil && escalation.Index == idx {
		return *escalation, true
	}
	for _, c := range candidates {
		if c.Index == idx {
			return c, true
		}
	}
	return swarm.CandidateResult{}, false
}

// interruptCheck — проверка отмены до создания отчёта (опрос стенда, PrepareFrozenBase,
// предполётный гейт): прерванный прогон отчёта не имеет и возвращает ошибку прерывания.
// Гарантия для вызывающего: errors.Is(err, context.Canceled) истинно.
func interruptCheck(ctx context.Context) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("run interrupted: %w", ctxErr)
	}
	return nil
}

// interruptedReport оформляет отчёт прерванного прогона (D-012): статус INTERRUPTED,
// прерывание не записывается как отказ агента (judge_unavailable/probes_unavailable пусты),
// пустые записи незавершённых кандидатов убираются, артефакты сохраняются;
// возвращается ошибка, оборачивающая ошибку контекста (при сбое записи к ней
// присоединяется ошибка сохранения — errors.Is(err, context.Canceled) сохраняется).
func interruptedReport(em *emitter, report *RunReport, ctxErr error, t0 time.Time) (*RunReport, error) {
	report.Status = StatusInterrupted
	report.Error = fmt.Sprintf("run interrupted: %v", ctxErr)
	report.JudgeUnavailable = ""
	report.ProbesUnavailable = ""
	kept := make([]swarm.CandidateResult, 0, len(report.Candidates))
	for _, c := range report.Candidates {
		if c.Index != 0 {
			kept = append(kept, c)
		}
	}
	report.Candidates = kept
	report.WallSeconds = time.Since(t0).Seconds()
	return report, saveStamped(em, saveArtifacts, report, fmt.Errorf("run interrupted: %w", ctxErr))
}

// judgeUnavailable фиксирует штатный исход при отказе платного судьи: статус JUDGE_UNAVAILABLE,
// причина в отчёте, артефакты сохранены; repair(1) и эскалация не запускаются.
// Вердикт судьи роя сохраняется: fibe select допрогонит выбор с уже оплаченным разбором.
// Сбой записи делает исход ошибкой выполнения: отчёт на диске не соответствует реальности.
func (e *Engine) judgeUnavailable(em *emitter, report *RunReport, err error, t0 time.Time) (*RunReport, error) {
	report.Status = StatusJudgeUnavailable
	report.JudgeUnavailable = err.Error()
	report.Error = ""
	report.WallSeconds = time.Since(t0).Seconds()
	return report, saveStamped(em, saveArtifacts, report, nil)
}

// winnerAccepted определяет, что после судьи/repair уже есть принятое решение
// и платная эскалация не требуется.
func winnerAccepted(v *selector.JudgeVerdict) bool {
	return v != nil && v.Verdict == "winner" && v.WinnerIndex > 0
}

// advisoryCriticPrompt собирает промпт критика-консультанта (текст для модели).
func advisoryCriticPrompt(patch string) string {
	prompt := "You are an independent cross-family advisory code critic. You have no veto: " +
		"a human makes the final decision. Review the escalated patch and write short remarks "
	// Двоичное содержимое патча в запрос не уходит (design own-git-config §2а).
	prompt += "on correctness, edge cases and the risk of regressions.\n\nEscalated patch:\n" + gitx.TextPatch(patch)
	return prompt
}

// runAdvisoryCritic запускает бесплатного локального критика-консультанта
// (ModeReadOnly, без права veto) по эскалированному патчу. Ошибка критика не валит
// зелёную эскалацию: фиксируется как предупреждение в AdvisoryCritic. Вызов
// считается в em после создания копии (копия не создана — вызова не было),
// токены входят в счёт, если исполнитель их вернул.
func runAdvisoryCritic(ctx context.Context, repo *gitx.Repo, exec executor.Executor, prof config.Profile, taskID, frozenSHA, patch string, timeout time.Duration, isolated bool, env sandbox.Env, em *emitter) string {
	ws, err := repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{
		TaskID:           taskID,
		Name:             "advisory-critic",
		BaseCommit:       frozenSHA,
		IsolatedSnapshot: isolated,
	})
	if err != nil {
		return fmt.Sprintf("advisory critic (no veto): cannot create working copy: %v", err)
	}
	defer func() { _ = ws.Cleanup(context.Background()) }()

	em.startFreeCall()
	res, err := exec.Run(ctx, executor.ExecRequest{
		WorkDir: ws.Path,
		Prompt:  advisoryCriticPrompt(patch),
		Profile: prof,
		Mode:    executor.ModeReadOnly,
		Timeout: timeout,
		Sandbox: env,
		// Учёт попыток критика-консультанта (complete-token-accounting).
		UsageSink:  em.usageSink(),
		UsageOwner: "advisory-critic",
		UsageRole:  "critic",
	})
	em.addTokens(false, res.InputTokens, res.OutputTokens)
	if err != nil {
		return fmt.Sprintf("advisory critic (no veto): execution error: %v", err)
	}
	return res.ResultText
}

// ErrSaveArtifacts — сбой сохранения артефактов прогона (report.json, патчи и логи гейта
// кандидатов роя и repair-кандидата, judge.json).
var ErrSaveArtifacts = errors.New("save run artifacts")

// ErrStandUnavailable — локальный стенд недоступен: опрос /v1/models в RunTask
// или планировании завершился ошибкой при неотменённом контексте.
var ErrStandUnavailable = errors.New("query local model server")

// writeOrRemove записывает файл каталога прогона. При ошибке записи удаляет то,
// что осталось по этому пути (обрезанный либо старый файл), чтобы fibe select
// не прочитал чужое содержимое; ошибка удаления отбрасывается.
// Именно os.Remove, не os.RemoveAll: непустой каталог на месте файла остаётся нетронутым.
func writeOrRemove(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// sha256Hex — SHA-256 в нижнем шестнадцатеричном виде.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// setArtifactSum записывает сумму содержимого data для файла name каталога прогона;
// карта создаётся при первом вызове, ключ — имя файла без каталога (task.md, c1.patch, repair1.patch).
func (r *RunReport) setArtifactSum(name string, data []byte) {
	if r.ArtifactSHA256 == nil {
		r.ArtifactSHA256 = make(map[string]string)
	}
	r.ArtifactSHA256[name] = sha256Hex(data)
}

// saveStamped пишет в отчёт снимок счёта (design §2) и сохраняет артефакты
// через saveJoin.
func saveStamped(em *emitter, save func(*RunReport) error, report *RunReport, err error) error {
	if em.timing != nil {
		em.timing.Close()
		report.Timing = em.timing.Snapshot()
	}
	if em.session != nil {
		em.session.Close()
		report.Generation = append(em.previousGeneration, em.session.History()...)
	}
	em.stamp(report)
	return saveJoin(save, report, err)
}

// saveJoin сохраняет артефакты функцией save и присоединяет ошибку записи к err
// (errors.Join); при успешной записи возвращает err без изменений.
// Сбой сохранения распознаётся вызывающим через errors.Is(err, ErrSaveArtifacts).
func saveJoin(save func(*RunReport) error, report *RunReport, err error) error {
	if sErr := save(report); sErr != nil {
		return errors.Join(err, fmt.Errorf("%w: %w", ErrSaveArtifacts, sErr))
	}
	return err
}

// saveProbeFiles целиком заменяет каталог probes/: старые файлы удаляются,
// затем записываются зонды этого прогона по их путям и логи непройденных
// ячеек (<путь>.c<N>.log). Ошибки отбрасываются: сбой записи не меняет
// исход прогона (design keep-probe-files §2).
func saveProbeFiles(runDir string, pm *selector.ProbeMatrix) {
	root := filepath.Join(runDir, "probes")
	// Старый каталог не удалён (закрыт или это ссылка на чужой) — не пишем:
	// зонды нового прогона не должны лечь в чужой каталог.
	if err := os.RemoveAll(root); err != nil {
		return
	}
	for rel, data := range pm.Sources {
		target := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			continue
		}
		_ = writeOrRemove(target, data)
	}
	for rel, byCand := range pm.Logs {
		for idx, text := range byCand {
			logPath := filepath.Join(root, filepath.FromSlash(rel)+fmt.Sprintf(".c%d.log", idx))
			if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
				continue
			}
			_ = writeOrRemove(logPath, []byte(text))
		}
	}
}

func saveArtifacts(rep *RunReport) error {
	if rep.RunDir == "" {
		return nil
	}
	// Сбой MkdirAll возвращается сразу: писать некуда (через saveJoin он тоже становится ErrSaveArtifacts).
	if err := os.MkdirAll(rep.RunDir, 0o755); err != nil {
		return err
	}
	// Суммы патчей перестраиваются до записи файлов и сериализации report.json: saveArtifacts
	// может отработать несколько раз за прогон, а interruptedReport убирает из Candidates
	// записи с Index == 0; в карте должны остаться ровно файлы этого report.json
	// (сумма task.md сохраняется). Логи гейта в карту не входят.
	for k := range rep.ArtifactSHA256 {
		if k != "task.md" {
			delete(rep.ArtifactSHA256, k)
		}
	}
	for _, c := range rep.Candidates {
		rep.setArtifactSum(fmt.Sprintf("c%d.patch", c.Index), []byte(c.Patch))
	}
	if rep.Repair != nil {
		rep.setArtifactSum("repair1.patch", []byte(rep.Repair.Patch))
	}
	// Ошибки записи файлов кандидата не прерывают цикл: report.json и остальные
	// кандидаты сохраняются при любом исходе; все сбои возвращаются одной ошибкой.
	var errs []error
	for _, c := range rep.Candidates {
		prefix := fmt.Sprintf("c%d", c.Index)
		if err := writeOrRemove(filepath.Join(rep.RunDir, prefix+".patch"), []byte(c.Patch)); err != nil {
			errs = append(errs, err)
		}
		if err := writeOrRemove(filepath.Join(rep.RunDir, prefix+".gate.log"), []byte(c.GateOutput)); err != nil {
			errs = append(errs, err)
		}
		if len(c.RawOutput) > 0 {
			// Транскрипт нативного агента содержит вывод инструментов (в том числе
			// terminal, мимо фильтра секретов) — файл читает только владелец. Файл
			// прошлого прогона с тем же id удаляется до записи: иначе новый транскрипт
			// лёг бы в файл со старыми правами 0644.
			rawPath := filepath.Join(rep.RunDir, prefix+".raw.json")
			_ = os.Remove(rawPath)
			_ = os.WriteFile(rawPath, c.RawOutput, 0o600)
		}
		// Полный транскрипт содержит исходный вывод инструментов без сжатия
		// (add-full-transcript §3): права те же 0600, старый файл удаляется до записи.
		// Кандидат без сжатия (RawOutput есть, FullOutput пуст) — устаревший файл
		// прошлого прогона с тем же id удаляется. Без RawOutput файлы не трогаем.
		fullPath := filepath.Join(rep.RunDir, prefix+".full.json")
		switch {
		case len(c.FullOutput) > 0:
			_ = os.Remove(fullPath)
			_ = os.WriteFile(fullPath, c.FullOutput, 0o600)
		case len(c.RawOutput) > 0:
			_ = os.Remove(fullPath)
		}
	}
	// Файлы repair-кандидата читает fibe select после repair(1) — их сбой записи
	// так же возвращается как сбой сохранения и не прерывает сохранение остальных файлов.
	if rep.Repair != nil {
		if err := writeOrRemove(filepath.Join(rep.RunDir, "repair1.patch"), []byte(rep.Repair.Patch)); err != nil {
			errs = append(errs, err)
		}
		if err := writeOrRemove(filepath.Join(rep.RunDir, "repair1.gate.log"), []byte(rep.Repair.GateOutput)); err != nil {
			errs = append(errs, err)
		}
	}
	// Файлы попыток test_author fibe select не читает: их сбой записи отбрасывается,
	// но не записавшийся файл удаляется, чтобы не остался файл прошлого прогона.
	if rep.TestAuthor != nil {
		for _, a := range rep.TestAuthor.Attempts {
			prefix := fmt.Sprintf("test_author%d", a.Attempt)
			_ = writeOrRemove(filepath.Join(rep.RunDir, prefix+".patch"), []byte(a.Patch))
			logPath := filepath.Join(rep.RunDir, prefix+".gate.log")
			if a.Fix && !a.GateStarted {
				if err := os.Remove(logPath); err != nil && !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, fmt.Errorf("remove stale correction log: %w", err))
				}
			} else {
				_ = writeOrRemove(logPath, []byte(a.GateOutput))
			}
		}
	}
	if rep.Escalation != nil {
		_ = os.WriteFile(filepath.Join(rep.RunDir, "escalate.patch"), []byte(rep.Escalation.Patch), 0o644)
		_ = os.WriteFile(filepath.Join(rep.RunDir, "escalate.gate.log"), []byte(rep.Escalation.GateOutput), 0o644)
	}
	if rep.AdvisoryCritic != "" {
		_ = os.WriteFile(filepath.Join(rep.RunDir, "advisory_critic.txt"), []byte(rep.AdvisoryCritic), 0o644)
	}
	// Зонды и логи непройденных ячеек: сбой записи не входит в ошибки сохранения.
	if rep.Probes != nil && rep.Probes.Sources != nil {
		saveProbeFiles(rep.RunDir, rep.Probes)
	}
	// judge.json читает fibe select после JUDGE_UNAVAILABLE: его сбой записи так же
	// возвращается как сбой сохранения; не записавшийся файл удаляется, чтобы на его
	// месте не остался judge.json прошлого прогона, противоречащий report.json.
	if rep.Judge != nil {
		jBytes, err := json.MarshalIndent(rep.Judge, "", "  ")
		if err == nil {
			if err := writeOrRemove(filepath.Join(rep.RunDir, "judge.json"), jBytes); err != nil {
				errs = append(errs, err)
			}
		}
	}
	rBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		errs = append(errs, err)
		return errors.Join(errs...)
	}
	if err := os.WriteFile(filepath.Join(rep.RunDir, "report.json"), rBytes, 0o644); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// insideWorkTree — каталог внутри рабочей копии git: fibe doctor вне
// репозитория не проверяет набор проекта (решение 12 swarm-any-language).
func insideWorkTree(ctx context.Context, dir string) bool {
	res, err := gitx.Run(ctx, dir, nil, nil, "rev-parse", "--is-inside-work-tree")
	return err == nil && res.ExitCode == 0 && strings.TrimSpace(string(res.Stdout)) == "true"
}
