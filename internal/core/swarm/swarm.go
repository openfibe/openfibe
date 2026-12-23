// Package swarm реализует валидацию Cross-Family Rule, параллельный прогон
// кандидатов best_of_n с учётом optimal_jobs и ракурсов диверсификации,
// а также локальный дожим repair(1).
package swarm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/timing"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// Lens задаёт инженерный ракурс кандидата при диверсификации контекста.
type Lens string

const (
	LensSurgical     Lens = "surgical"
	LensContract     Lens = "contract"
	LensBoundary     Lens = "boundary"
	LensSimplicity   Lens = "simplicity"
	LensReliability  Lens = "reliability"
	LensSecurity     Lens = "security"
	LensArchitecture Lens = "architecture"
	LensPerformance  Lens = "performance"
)

// LensesFor назначает ракурсы по номеру кандидата. Для -n выше восьми цикл повторяется.
func LensesFor(n int) []Lens {
	order := []Lens{
		LensSurgical, LensContract, LensBoundary, LensSimplicity,
		LensReliability, LensSecurity, LensArchitecture, LensPerformance,
	}
	out := make([]Lens, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, order[i%len(order)])
	}
	return out
}

// FrozenTestsRuleFor — правило о замороженных тестах по набору (swarm-any-language):
// у go и без набора — frozenTestsRule, у других — шаблоны тестовых файлов набора.
// У подпроекта (swarm-subprojects) правило начинается с его каталога.
func FrozenTestsRuleFor(tc *toolchain.Toolchain) string {
	if tc != nil && tc.Dir != "" {
		cp := *tc
		cp.Dir = ""
		return "Project: the task belongs to the project in " + tc.Dir + "/, its check runs in that directory. " +
			"The test files of the other projects of the repository are frozen too.\n" + FrozenTestsRuleFor(&cp)
	}
	if tc == nil || tc.GoSyntax {
		return frozenTestsRule
	}
	return "Frozen tests: the test files of the base commit (" + strings.Join(tc.Tests, ", ") + ") must not be changed or deleted, " +
		"a candidate that does it is disqualified. This rule takes precedence over the task text: if the task asks to add or change tests, write them in a new test file."
}

// frozenTestsRule — правило для кандидата (текст для модели): тесты базового коммита заморожены.
const frozenTestsRule = "Frozen tests: the *_test.go files and the testdata files of the base commit must not be changed or deleted, a candidate that does it is disqualified. This rule takes precedence over the task text: if the task asks to add or change tests, write them in a new *_test.go file."

// LensInstruction возвращает текст рамки для указанного ракурса.
func LensInstruction(l Lens) string {
	switch l {
	case LensSurgical:
		return "Angle surgical: make a minimal, surgically precise change exactly at the point of the defect, without needless restructuring of the surrounding code."
	case LensContract:
		return "Angle contract: first read the calling code, the neighboring packages, AGENTS.md and the domain invariants of state and channels; check every entry point of the entity you change, and only then make the change."
	case LensBoundary:
		return "Angle boundary: check boundary modes and failures: the order of context.WithTimeout/cancel, independence from the order of elements in collections, overflows, empty and unconfirmed states."
	case LensSimplicity:
		return "Angle simplicity: solve the full task with clear control flow. Reuse existing helpers and avoid duplicate logic, unnecessary branches and new abstractions."
	case LensReliability:
		return "Angle reliability: trace what happens if an operation fails halfway or is retried. Preserve consistent state, release resources and avoid duplicate side effects."
	case LensSecurity:
		return "Angle security: trace untrusted input across trust boundaries. Enforce existing permissions, validate input at entry points and keep secrets out of output and logs."
	case LensArchitecture:
		return "Angle architecture: identify the module responsible for the behavior. Keep dependencies in the established direction and avoid unrelated restructuring."
	case LensPerformance:
		return "Angle performance: check the cost of the changed path as input grows. Avoid repeated work, unnecessary I/O and excess allocations without speculative optimization."
	default:
		return ""
	}
}

// ValidateCrossFamily проверяет универсальный инвариант: проверяющая роль
// не может принадлежать тому же модельному семейству, что автор кода.
func ValidateCrossFamily(authorFamily, checkerFamily, checkerRole string) error {
	a := strings.ToLower(strings.TrimSpace(authorFamily))
	c := strings.ToLower(strings.TrimSpace(checkerFamily))
	if a == "" || c == "" {
		return fmt.Errorf("Cross-Family Rule: model family is not set (author=%q, %s=%q)", authorFamily, checkerRole, checkerFamily)
	}
	if a == c {
		return fmt.Errorf("Cross-Family Rule violation: role %s (family=%q) cannot check code of the same family (family=%q)", checkerRole, c, a)
	}
	return nil
}

// AgentExecutor — узкий интерфейс исполнителя на стороне потребителя swarm.
type AgentExecutor interface {
	Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
}

// CandidateResult хранит итог прогона одного кандидата.
type CandidateResult struct {
	Index       int         `json:"index"`
	Lens        Lens        `json:"lens"`
	ProfileName string      `json:"profile_name"`
	Model       string      `json:"model"`
	Family      string      `json:"family"`
	Lane        config.Lane `json:"lane"`
	// Executor — действительный исполнитель кандидата (config.Profile.ExecutorName).
	Executor   string        `json:"executor"`
	GatePassed bool          `json:"gate_passed"`
	DQ         gate.DQReason `json:"dq,omitempty"`
	// FilterRefused — кандидат отклонён из-за файла под фильтром git в
	// изолированном снимке (design untrusted-repo-edges §4).
	FilterRefused bool          `json:"filter_refused,omitempty"`
	TamperedFiles []string      `json:"tampered_files,omitempty"`
	TimedOut      bool          `json:"timed_out"`
	ExitCode      int           `json:"exit_code"`
	Duration      time.Duration `json:"duration"`
	Patch         string        `json:"-"`
	DiffLines     int           `json:"diff_lines"`
	SourceFiles   []string      `json:"source_files,omitempty"`
	GateOutput    string        `json:"-"`
	RawOutput     []byte        `json:"-"`
	// FullOutput — полный транскрипт кандидата без сжатия истории (add-full-transcript);
	// пусто, если сжатие не срабатывало или исполнитель его не заполняет.
	FullOutput   []byte `json:"-"`
	Turns        int    `json:"turns"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	// SkillsInvoked — имена скиллов, загруженных агентом через invoke_skill
	// (пусто — поле отсутствует в report.json).
	SkillsInvoked []string `json:"skills_invoked,omitempty"`
	// GateInterrupted — гейт платного кандидата прерван сигналом: патч оплачен и сохранён,
	// но гейт не завершён (keep-paid-patch-on-interrupt).
	GateInterrupted bool `json:"gate_interrupted,omitempty"`
}

// BestOfNOptions задаёт параметры прогона роя best_of_n.
type BestOfNOptions struct {
	TaskID           string
	TaskPrompt       string
	FrozenBase       string
	Manifest         *gate.Manifest
	GateMode         gate.Mode
	GateCmd          string
	GateTimeout      time.Duration
	LocalProfile     config.Profile
	ExtraPaidProfile *config.Profile // опциональный +1 облачный кандидат для --quality
	N                int
	OptimalJobs      int
	AgentTimeout     time.Duration
	IsolatedSnapshot bool
	// Skills — каталог скиллов прогона для кандидатов (общий путь runOne);
	// использует только NativeExecutor.
	Skills []executor.SkillRef
	// Sandbox — среда исполнения кода кандидата и гейта (design add-sandbox §6);
	// nil — машина пользователя. Repair и эскалация получают её через Base.
	Sandbox sandbox.Env
	// OnCandidateStart вызывается, когда кандидат реально стартует: после захвата слота
	// семафора, а у cli при serial — и очереди команд проекта.
	OnCandidateStart func(index int, lens Lens, profile config.Profile)
	// OnCandidateGate — гейт кандидата роя начался или, при waiting, ждёт очереди
	// команд проекта (serial-commands); у repair и эскалации не вызывается.
	OnCandidateGate func(index int, lens Lens, waiting bool)
	// OnCandidateDone вызывается после runOne без ошибки.
	OnCandidateDone func(CandidateResult)
	// OnExecResult получает ответ исполнителя сразу после его вызова (через Base — и у
	// repair с эскалацией), до диффа и гейта: прерывание не теряет токены. nil — не нужен.
	OnExecResult func(profile config.Profile, res executor.ExecResult)
	// UsageSink — приёмник наблюдений расхода попыток (complete-token-accounting):
	// каждая отправка кандидата, дожима и эскалации фиксируется со своим
	// владельцем и ролью; nil — учёт не ведётся.
	UsageSink executor.UsageSink
	// OnProgress получает ход агента кандидата (а через Base — repair и
	// эскалации); nil — не нужен. Вызывается из горутин кандидатов.
	OnProgress func(index int, lens Lens, p executor.AgentProgress)
	// Toolchain — набор инструментов проекта: правило о замороженных тестах;
	// nil — набор go (swarm-any-language).
	Toolchain *toolchain.Toolchain
	// CheckDuration — сколько проверка шла на базе до кандидатов; 0 — неизвестно.
	CheckDuration time.Duration
	// turn — место кандидата в очереди команд проекта; nil — очереди нет.
	turn            *turn
	OnExecutorStart func()
}

// turn — место одного кандидата в очереди команд проекта (serial-commands): занятое
// под гейт или, у cli, под всю работу держится до итога кандидата.
type turn struct {
	queue   *executor.Queue
	release func() // не nil — занято
}

func (t *turn) take(ctx context.Context, onWait func()) error {
	if t == nil || t.release != nil {
		return nil
	}
	release, err := t.queue.Acquire(ctx, onWait)
	if err != nil {
		return err
	}
	t.release = release
	return nil
}

// agentQueue — очередь для команд агента; кандидат, который её уже держит, ждал бы себя.
func (t *turn) agentQueue() *executor.Queue {
	if t == nil || t.release != nil {
		return nil
	}
	return t.queue
}

func (t *turn) leave() {
	if t != nil && t.release != nil {
		t.release()
	}
}

// Runner оркестрирует параллельный прогон кандидатов в изолированных рабочих копиях.
type Runner struct {
	repo *gitx.Repo
	exec AgentExecutor
}

// NewRunner создаёт Runner с явной передачей зависимостей.
func NewRunner(repo *gitx.Repo, exec AgentExecutor) *Runner {
	return &Runner{repo: repo, exec: exec}
}

// RunBestOfN запускает N локальных кандидатов (плюс опциональный платный кандидат в --quality),
// соблюдая лимит параллельности OptimalJobs, проверяет заморозку тестов и прогоняет гейт.
func (r *Runner) RunBestOfN(ctx context.Context, opts BestOfNOptions) ([]CandidateResult, error) {
	if opts.N <= 0 {
		return nil, fmt.Errorf("number of candidates N must be > 0, got %d", opts.N)
	}
	// serial ограничивает команды проекта, а не кандидатов (serial-commands).
	var queue *executor.Queue
	if opts.Toolchain != nil && opts.Toolchain.Serial {
		queue = executor.ProjectQueue(ctx)
		if queue == nil {
			queue = &executor.Queue{}
		}
	}
	maxJobs := opts.OptimalJobs
	if maxJobs <= 0 {
		maxJobs = 1
	}

	type jobSpec struct {
		index   int
		lens    Lens
		profile config.Profile
		name    string
	}

	lenses := LensesFor(opts.N)
	specs := make([]jobSpec, 0, opts.N+1)
	for i := 0; i < opts.N; i++ {
		specs = append(specs, jobSpec{
			index:   i + 1,
			lens:    lenses[i],
			profile: opts.LocalProfile,
			name:    fmt.Sprintf("c%d", i+1),
		})
	}
	if opts.ExtraPaidProfile != nil {
		specs = append(specs, jobSpec{
			index:   opts.N + 1,
			lens:    LensContract,
			profile: *opts.ExtraPaidProfile,
			name:    fmt.Sprintf("c%d-paid", opts.N+1),
		})
	}

	results := make([]CandidateResult, len(specs))
	sem := make(chan struct{}, maxJobs)
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error
	fail := func(err error) {
		errMu.Lock()
		defer errMu.Unlock()
		if firstErr == nil {
			firstErr = err
		}
	}

	for idx, sp := range specs {
		wg.Add(1)
		go func(pos int, s jobSpec) {
			defer wg.Done()
			ctx := timing.Agent(ctx, "candidate", s.index)
			// Локальные слоты ограничиваем по optimal_jobs; платный кандидат идёт вне
			// локального GPU-слота.
			if s.profile.Lane != config.LanePaid {
				_, wait := timing.Begin(ctx, "waiting_slot")
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					wait("cancelled")
					fail(ctx.Err())
					return
				}
				wait("ok")
				defer func() { <-sem }()
				// Кандидат, дождавшийся слота уже после отмены, не стартует: следов не оставляет.
				if ctx.Err() != nil {
					fail(ctx.Err())
					return
				}
				var release func(string)
				ctx, release = timing.Begin(ctx, "slot")
				defer release("ok")
			}
			opts := opts
			if queue != nil {
				opts.turn = &turn{queue: queue}
				// Следующий начинает после итога этого кандидата, а не раньше.
				defer opts.turn.leave()
				// Команды cli системе не видны: он держит очередь всю работу. У codex
				// команды исполняет сама система, и в очередь встаёт каждая.
				if s.profile.ExecutorName() == config.ExecutorCLI && s.profile.Kind != config.KindCodexSub {
					var done func(string)
					err := opts.turn.take(ctx, func() { _, done = timing.Begin(ctx, "waiting_command") })
					if done != nil {
						done(timing.Result(ctx, err))
					}
					if err != nil {
						fail(err)
						return
					}
				}
			}
			if opts.OnCandidateStart != nil {
				opts.OnCandidateStart(s.index, s.lens, s.profile)
			}
			res, err := r.runOne(ctx, opts, s.index, s.name, s.lens, s.profile, "")
			// Итог сообщается только завершившемуся кандидату: при системной
			// ошибке res нулевой, и в прогрессе появился бы ложный gate=red.
			if err == nil && opts.OnCandidateDone != nil {
				opts.OnCandidateDone(res)
			}
			if err != nil {
				fail(err)
				// Кандидат с прерванным гейтом стоит денег: оплаченный патч
				// сохраняется в результаты даже при ошибке роя (итог не сообщается).
				if res.GateInterrupted {
					results[pos] = res
				}
				return
			}
			results[pos] = res
		}(idx, sp)
	}

	wg.Wait()
	if firstErr != nil {
		return results, firstErr
	}
	return results, nil
}

// RepairOptions задаёт параметры одной локальной итерации дожима repair(1).
type RepairOptions struct {
	Base        BestOfNOptions
	SeedPatch   string
	Feedback    string
	RepairIndex int
}

// RunRepair выполняет ровно одну локальную итерацию доработки поверх SeedPatch с учётом Feedback.
func (r *Runner) RunRepair(ctx context.Context, opts RepairOptions) (CandidateResult, error) {
	idx := opts.RepairIndex
	if idx <= 0 {
		idx = opts.Base.N + 10
	}
	opts.Base.OnCandidateGate = nil
	return r.runOne(timing.Agent(ctx, "repair", idx), opts.Base, idx, "repair1", LensContract, opts.Base.LocalProfile, opts.SeedPatch, opts.Feedback)
}

// EscalateOptions задаёт параметры ровно одной платной эскалации escalate(1).
type EscalateOptions struct {
	Base          BestOfNOptions
	PaidProfile   config.Profile // платный профиль эскалации (например, claude-sonnet)
	Feedback      string         // сводка предыдущих отказов для промпта
	EscalateIndex int            // индекс кандидата-эскалации (0 = авто)
}

// RunEscalate выполняет ровно одну платную эскалацию: чистый worktree от FrozenBase
// (сломанный локальный патч не накладывается — модель чинит с чистого листа, получая
// сводку предыдущих отказов в промпте), с проверкой Hash Lock (gate.VerifyManifest) и прогоном гейта.
func (r *Runner) RunEscalate(ctx context.Context, opts EscalateOptions) (CandidateResult, error) {
	idx := opts.EscalateIndex
	if idx <= 0 {
		idx = opts.Base.N + 20
	}
	opts.Base.OnCandidateGate = nil
	return r.runOne(timing.Agent(ctx, "escalate", idx), opts.Base, idx, "escalate", LensContract, opts.PaidProfile, "", opts.Feedback)
}

// repairFeedbackHeader — заголовок блока замечаний предыдущей проверки в промпте
// дожима/эскалации; читается моделью.
const repairFeedbackHeader = "\n\nFindings of the previous check (fix every listed defect):\n"

// paidDiffTimeout — срок снятия диффа платного кандидата на неотменяемом контексте:
// git add -A и два git diff на практике занимают доли секунды (design §2).
const paidDiffTimeout = 30 * time.Second

// attemptRoleOf определяет роль попытки по имени рабочей копии: дожим — repair,
// эскалация — escalate, остальные кандидаты роя — candidate.
func attemptRoleOf(name string) string {
	switch name {
	case "repair1":
		return "repair"
	case "escalate":
		return "escalate"
	default:
		return "candidate"
	}
}

func (r *Runner) runOne(ctx context.Context, opts BestOfNOptions, index int, name string, lens Lens, profile config.Profile, seedPatch string, feedback ...string) (CandidateResult, error) {
	// Дожим и эскалация приходят сюда без очереди основного отбора.
	if q := executor.ProjectQueue(ctx); q != nil && opts.turn == nil && opts.Toolchain != nil && opts.Toolchain.Serial {
		opts.turn = &turn{queue: q}
		defer opts.turn.leave()
		if profile.ExecutorName() == config.ExecutorCLI && profile.Kind != config.KindCodexSub {
			var done func(string)
			err := opts.turn.take(ctx, func() { _, done = timing.Begin(ctx, "waiting_command") })
			if done != nil {
				done(timing.Result(ctx, err))
			}
			if err != nil {
				return CandidateResult{}, fmt.Errorf("wait for project command: %w", err)
			}
		}
	}
	workspaceCtx, finishWorkspace := timing.Begin(ctx, "workspace")
	ws, err := r.repo.CreateWorkspace(workspaceCtx, gitx.WorkspaceOptions{
		TaskID:           opts.TaskID,
		Name:             name,
		BaseCommit:       opts.FrozenBase,
		IsolatedSnapshot: opts.IsolatedSnapshot,
		WithDeps:         true,
	})
	finishWorkspace(timing.Result(ctx, err))
	if err != nil {
		return CandidateResult{}, fmt.Errorf("create working copy %s: %w", name, err)
	}
	defer func() { _ = ws.Cleanup(context.Background()) }()

	if strings.TrimSpace(seedPatch) != "" {
		// Патч победителя — в файлы и в индекс копии (design exact-candidate-tree §4).
		if applyErr := ws.ApplyPatch(ctx, seedPatch); applyErr != nil {
			return CandidateResult{}, fmt.Errorf("apply seed patch for %s: %w", name, applyErr)
		}
	}

	prompt := opts.TaskPrompt
	if len(feedback) > 0 && strings.TrimSpace(feedback[0]) != "" {
		prompt += repairFeedbackHeader + feedback[0]
	}

	var onProgress func(executor.AgentProgress)
	if opts.OnProgress != nil {
		onProgress = func(p executor.AgentProgress) { opts.OnProgress(index, lens, p) }
	}
	// Учёт попыток роя: владелец — непосредственный агент, роль — её вид
	// (complete-token-accounting).
	var usageSink executor.UsageSink
	usageOwner := ""
	if opts.UsageSink != nil {
		usageSink = opts.UsageSink
		usageOwner = fmt.Sprintf("%s-%d", attemptRoleOf(name), index)
	}
	execCtx, finishExec := timing.Begin(ctx, "executor")
	if opts.OnExecutorStart != nil {
		opts.OnExecutorStart()
	}
	execRes, err := r.exec.Run(execCtx, executor.ExecRequest{
		WorkDir:      ws.Path,
		Prompt:       prompt,
		SystemAppend: LensInstruction(lens) + "\n\n" + FrozenTestsRuleFor(opts.Toolchain),
		Profile:      profile,
		Mode:         executor.ModeImplement,
		Timeout:      opts.AgentTimeout,
		Skills:       opts.Skills,
		Sandbox:      opts.Sandbox,
		OnProgress:   onProgress,
		Toolchain:    opts.Toolchain,
		Queue:        opts.turn.agentQueue(),
		UsageSink:    usageSink,
		UsageOwner:   usageOwner,
		UsageRole:    attemptRoleOf(name),

		CheckDuration: opts.CheckDuration,
	})
	finishExec(timing.Completed(ctx, err, execRes.TimedOut, execRes.IsError || execRes.ExitCode != 0))
	if opts.OnExecResult != nil {
		opts.OnExecResult(profile, execRes)
	}
	if err != nil {
		// Заражение копии исполнителя — не системная ошибка роя, а дисквалификация
		// кандидата (design add-sandbox §13): копия уже уведена в карантин,
		// дифф не снимается и гейт не запускается. Текст ошибки заражения
		// (с путём остатка, если он есть) попадает в GateOutput кандидата.
		if errors.Is(err, sandbox.ErrTainted) {
			return CandidateResult{
				Index:       index,
				Lens:        lens,
				ProfileName: profile.Name,
				Model:       profile.Model,
				Family:      profile.Family,
				Lane:        profile.Lane,
				Executor:    profile.ExecutorName(),
				DQ:          gate.DQSandboxTainted,
				GateOutput:  err.Error(),
			}, nil
		}
		return CandidateResult{}, fmt.Errorf("run candidate %s: %w", name, err)
	}

	cand := CandidateResult{
		Index:         index,
		Lens:          lens,
		ProfileName:   profile.Name,
		Model:         profile.Model,
		Family:        profile.Family,
		Lane:          profile.Lane,
		Executor:      profile.ExecutorName(),
		TimedOut:      execRes.TimedOut,
		ExitCode:      execRes.ExitCode,
		Duration:      execRes.Duration,
		RawOutput:     execRes.RawOutput,
		FullOutput:    execRes.FullOutput,
		Turns:         execRes.Turns,
		InputTokens:   execRes.InputTokens,
		OutputTokens:  execRes.OutputTokens,
		SkillsInvoked: execRes.SkillsInvoked,
	}

	// Дифф платного кандидата снимается на неотменяемом контексте со сроком:
	// сигнал между ответом исполнителя и гейтом не должен обрывать оплаченную работу.
	diffCtx := ctx
	if profile.Lane == config.LanePaid {
		var cancelDiff context.CancelFunc
		diffCtx, cancelDiff = context.WithTimeout(context.WithoutCancel(ctx), paidDiffTimeout)
		defer cancelDiff()
	}
	diff, err := ws.Diff(diffCtx)
	if err != nil {
		// Потерянная рабочая копия — дисквалификация кандидата, а не ошибка роя
		// (design workspace-boundaries §3): данные о работе исполнителя сохраняются.
		if errors.Is(err, gitx.ErrWorkspaceLost) {
			cand.DQ = gate.DQWorkspaceLost
			cand.GateOutput = err.Error()
			return cand, nil
		}
		// Отказ git в целой копии при снятии диффа — тоже дисквалификация
		// кандидата, а не ошибка роя (design candidate-diff-failure §3):
		// данные о работе исполнителя сохраняются, рой продолжается.
		if errors.Is(err, gitx.ErrDiffFailed) {
			cand.DQ = gate.DQDiffFailed
			// Отказ именно из-за файла под фильтром — отдельный признак
			// (design untrusted-repo-edges §4).
			var ffe *gitx.FilteredFileError
			cand.FilterRefused = errors.As(err, &ffe)
			cand.GateOutput = err.Error()
			return cand, nil
		}
		return cand, fmt.Errorf("take diff of %s: %w", name, err)
	}
	cand.Patch = diff.Patch
	cand.DiffLines = diff.DiffLines
	cand.SourceFiles = diff.SourceFiles

	return checkPatch(ctx, opts, ws, name, cand)
}

func checkPatch(ctx context.Context, opts BestOfNOptions, ws *gitx.Workspace, name string, cand CandidateResult) (CandidateResult, error) {
	tampered, err := gate.VerifyManifest(ws.Path, opts.Manifest)
	if err != nil {
		return cand, fmt.Errorf("check frozen tests of %s: %w", name, err)
	}
	if len(tampered) > 0 {
		cand.DQ = gate.DQTestTampered
		cand.TamperedFiles = tampered
		return cand, nil
	}

	if opts.GateMode == gate.ModeRegression && cand.DiffLines == 0 {
		cand.DQ = gate.DQEmptyDiff
		return cand, nil
	}

	onGate := func(waiting bool) {
		if opts.OnCandidateGate != nil {
			opts.OnCandidateGate(cand.Index, cand.Lens, waiting)
		}
	}
	var gRes gate.Result
	var waited func(string)
	err = opts.turn.take(ctx, func() { _, waited = timing.Begin(ctx, "waiting_command"); onGate(true) })
	if waited != nil {
		waited(timing.Result(ctx, err))
	}
	if err == nil {
		onGate(false)
		gateCtx, done := timing.Begin(ctx, "gate")
		gRes, err = gate.RunIn(gateCtx, opts.Sandbox, ws.Path, opts.GateCmd, opts.GateTimeout)
		if gRes.TimedOut {
			done("timeout")
		} else if err != nil || !gRes.Passed {
			done("error")
		} else {
			done("ok")
		}
	}
	if err != nil {
		// Заражение копии гейтом — так же дисквалификация кандидата, а не ошибка роя
		// (design add-sandbox §13): git в этой копии на машине не запускается.
		// В GateOutput — вывод команды гейта и текст ошибки заражения.
		if errors.Is(err, sandbox.ErrTainted) {
			cand.DQ = gate.DQSandboxTainted
			cand.GateOutput = gRes.Output + "\n" + err.Error()
			return cand, nil
		}
		// Гейт платного кандидата прерван сигналом: проверяем контекст, а не тип ошибки
		// (с снятым контейнером в песочнице возможна sandbox.ErrRuntime); оплаченный
		// патч сохраняется, но честно помечается как непроверенный (design §1).
		if ctx.Err() != nil && cand.Lane == config.LanePaid {
			cand.GateInterrupted = true
		}
		return cand, fmt.Errorf("run gate for %s: %w", name, err)
	}
	cand.GatePassed = gRes.Passed
	cand.GateOutput = gRes.Output
	if gRes.TimedOut {
		// Убитый по сроку гейт часто не успевает ничего напечатать (go test копит
		// вывод пакета до конца): без этой строки лог пуст и причина не видна.
		note := "gate timed out"
		if opts.GateTimeout > 0 {
			note += " after " + opts.GateTimeout.String()
		}
		if out := strings.TrimRight(cand.GateOutput, "\n"); out != "" {
			note = out + "\n" + note
		}
		cand.GateOutput = note + "\n"
	}
	return cand, nil
}
