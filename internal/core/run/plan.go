package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/scheduler"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/planner"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/store"
	"github.com/openfibe/openfibe/internal/core/timing"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// add-plan-and-do: автономные входы fibe plan и fibe do (design §3–§4).

// PlanSpec описывает входные параметры fibe plan.
type PlanSpec struct {
	TaskID       string
	RepoRoot     string
	Request      string
	BaseRef      string
	Slider       Slider
	AgentTimeout time.Duration
	Config       *config.Config
	History      []store.Cell
	OnEvent      func(Event)
	OnTiming     func(*timing.Summary)
	// IgnoreRepoSettings — не читать настройки репозитория (design sandbox-repo-trust §4).
	IgnoreRepoSettings bool
	// Toolchain — набор инструментов проекта; nil — buildPlan определяет его сам
	// до вызова планировщика (swarm-any-language).
	Toolchain *toolchain.Toolchain
}

// ErrPlanFailed — планировщик не дал валидного плана (отказ агента или исчерпаны попытки).
var ErrPlanFailed = errors.New("planner did not produce a valid plan")

// normalizePlanSpec приводит PlanSpec к рабочим значениям: ползунок, базовая
// ссылка и срок агента — как у fibe run; идентификатор задачи — t-<время>.
func normalizePlanSpec(spec PlanSpec) PlanSpec {
	if spec.TaskID == "" {
		spec.TaskID = fmt.Sprintf("t-%s", time.Now().Format("20060102-150405"))
	}
	if spec.Slider == "" {
		spec.Slider = SliderBalanced
	}
	if strings.TrimSpace(spec.BaseRef) == "" {
		spec.BaseRef = "HEAD"
	}
	if spec.AgentTimeout <= 0 {
		spec.AgentTimeout = 20 * time.Minute
	}
	return spec
}

// buildPlan — общее тело PlanTask и DoTask: планировщик вызывается в отдельном
// рабочем дереве от базового коммита в платной полосе, в режиме только чтения,
// с JSON-схемой плана (design §3). Попытки: 3, при cheap — 1; отказ агента
// не повторяется; начатый платный вызов учитывается всегда (D-011 c).
// Второй результат — набор плана: заданный, корня или выбранного подпроекта.
func (e *Engine) buildPlan(ctx context.Context, spec PlanSpec, em *emitter) (*planner.Saved, *toolchain.Toolchain, error) {
	if strings.TrimSpace(spec.Request) == "" {
		return nil, nil, errors.New("task text is empty")
	}
	spec = normalizePlanSpec(spec)
	// Без набора инструментов и без подпроектов планировщик не вызывается
	// (спека project-toolchain «Планировщик без набора»); при нескольких
	// подпроектах подпроект выбирает планировщик (swarm-subprojects).
	var projects []toolchain.Toolchain
	if spec.Toolchain == nil {
		tc, err := toolchain.ResolveAt(ctx, spec.RepoRoot, spec.BaseRef, spec.Config)
		var pe *toolchain.ProjectsError
		switch {
		case errors.As(err, &pe):
			projects = pe.Projects
		case err != nil:
			return nil, nil, err
		default:
			spec.Toolchain = &tc
		}
	}
	schema := planner.SchemaFor(spec.Toolchain)
	if len(projects) > 0 {
		schema = planner.SchemaForProjects(projects)
	}

	// Профили — режима ползунка; планировщик работает на профиле planner
	// (а без него — на платном) при любом ползунке, и в --cheap.
	localProf, _, err := resolveProfiles(spec.Config, spec.Slider)
	if err != nil {
		return nil, nil, err
	}
	plannerProf, err := plannerProfile(spec.Config, spec.Slider)
	if err != nil {
		return nil, nil, err
	}
	mode, err := spec.Config.Mode(string(spec.Slider))
	if err != nil {
		return nil, nil, err
	}

	// Активная модель стенда и optimal_jobs — для промпта планировщика.
	standModel := localProf.Model
	optimalJobs := localProf.OptimalJobs
	if localProf.Kind == config.KindLocalStand {
		observe := scheduler.From(ctx).Probe(localProf)
		probeRes, pErr := e.prober.Probe(ctx, localProf)
		if pErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, nil, fmt.Errorf("planning interrupted: %w", ctxErr)
			}
			// Текст ошибки прежний: ErrStandUnavailable уже содержит префикс.
			return nil, nil, fmt.Errorf("%w: %w", ErrStandUnavailable, pErr)
		}
		observe(probeRes.ModelID)
		if probeRes.ModelID != "" {
			standModel = probeRes.ModelID
		}
		if probeRes.OptimalJobs > 0 {
			optimalJobs = probeRes.OptimalJobs
		}
	}

	repo := gitx.NewRepoShared(spec.RepoRoot, e.WorktreeLocks())
	baseSHA, rErr := repo.ResolveRef(ctx, spec.BaseRef)
	if rErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, fmt.Errorf("planning interrupted: %w", ctxErr)
		}
		return nil, nil, fmt.Errorf("resolve planning base commit: %w", rErr)
	}
	// Планировщик видит ровно то, на чём пойдёт рой: рабочее дерево от базового коммита (решение 4).
	workCtx, doneWS := timing.Begin(ctx, "workspace")
	ws, wErr := repo.CreateWorkspace(workCtx, gitx.WorkspaceOptions{
		TaskID:     spec.TaskID,
		Name:       "plan",
		BaseCommit: baseSHA,
	})
	doneWS(timing.Result(ctx, wErr))
	if wErr != nil {
		return nil, nil, fmt.Errorf("create planner worktree: %w", wErr)
	}
	defer func() { _ = ws.Cleanup(context.Background()) }()

	agentsMD, _ := os.ReadFile(filepath.Join(ws.Path, "AGENTS.md"))
	configGateCmd := ""
	if spec.Config != nil {
		configGateCmd = spec.Config.GateCmd
	}

	// Попыток не больше потолка режима: у cheap он 1, ретраев не бывает.
	maxAttempts := min(3, mode.MaxPaidCalls)

	em.startAgent(StagePlan, plannerProf)
	used, inTokens, outTokens := 0, 0, 0
	var lastErrs []string
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		agentCtx, donePlan := timing.Begin(timing.Agent(ctx, "planner", 0), "executor")
		res, runErr := e.exec.Run(agentCtx, executor.ExecRequest{
			WorkDir: ws.Path,
			Prompt: planner.BuildPrompt(planner.PromptInput{
				Request:       spec.Request,
				AgentsMD:      string(agentsMD),
				Slider:        string(spec.Slider),
				StandModel:    standModel,
				OptimalJobs:   optimalJobs,
				ConfigGateCmd: configGateCmd,
				History:       spec.History,
				PrevErrors:    lastErrs,
				Toolchain:     spec.Toolchain,
				Projects:      planner.Offered(projects),
				ProjectsTotal: len(projects),
			}),
			Profile:            plannerProf,
			Mode:               executor.ModeReadOnly,
			JSONSchema:         schema,
			Timeout:            spec.AgentTimeout,
			IgnoreRepoSettings: spec.IgnoreRepoSettings,
			// Учёт попыток планировщика (complete-token-accounting).
			UsageSink:  em.usageSink(),
			UsageOwner: spec.TaskID,
			UsageRole:  "planner",
		})
		// Начатый платный вызов учитывается всегда: таймаут мог стоить денег (D-011 c).
		donePlan(timing.Completed(ctx, runErr, res.TimedOut, res.IsError || res.ExitCode != 0))
		em.spend(&used)
		inTokens, outTokens = inTokens+res.InputTokens, outTokens+res.OutputTokens
		// stage_usage несёт сумму попыток, а в счёт токены входят по одному разу.
		em.usage(StagePlan, inTokens, outTokens)
		em.addTokens(true, res.InputTokens, res.OutputTokens)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, fmt.Errorf("planning interrupted after %d paid calls: %w", used, ctxErr)
		}
		if runErr != nil || res.IsError || res.TimedOut {
			// Отказ платной полосы (лимит, таймаут) не лечится повтором: ретрая нет.
			reason := strings.TrimSpace(res.ResultText)
			if runErr != nil {
				reason = runErr.Error()
			}
			if reason == "" {
				reason = fmt.Sprintf("exit_code=%d", res.ExitCode)
			}
			return nil, nil, fmt.Errorf("%w: planner unavailable after %d paid calls: %s", ErrPlanFailed, used, reason)
		}
		plan, pErr := planner.Parse(res)
		if pErr != nil {
			lastErrs = []string{pErr.Error()}
			continue
		}
		tc := spec.Toolchain
		var errs []error
		if len(projects) > 0 {
			picked, prjErr := planner.ValidateProject(plan, projects)
			if prjErr != nil {
				errs = append(errs, prjErr)
			}
			tc = picked
		} else {
			plan.Project = ""
		}
		if len(errs) == 0 {
			errs = append(errs, planner.ValidateFor(plan, ws.Path, tc)...)
			errs = append(errs, planner.CheckPolicy(plan, planPolicy(spec.Config, tc))...)
		}
		if len(errs) == 0 {
			return &planner.Saved{
				Plan:      plan,
				TaskID:    spec.TaskID,
				Slider:    string(spec.Slider),
				BaseSHA:   baseSHA,
				PaidCalls: used,
				Request:   spec.Request,
			}, tc, nil
		}
		lastErrs = make([]string, 0, len(errs))
		for _, err := range errs {
			lastErrs = append(lastErrs, err.Error())
		}
	}
	return nil, nil, fmt.Errorf("%w: plan did not pass the validator after %d paid calls: %s",
		ErrPlanFailed, used, strings.Join(lastErrs, "; "))
}

// PlanTask строит план, сохраняет его в .fibe/plans/<id>.json и возвращает.
// Сбой записи файла возвращается вместе с планом: сам план валиден.
func (e *Engine) PlanTask(ctx context.Context, spec PlanSpec) (*planner.Saved, error) {
	spec = normalizePlanSpec(spec)
	if err := ValidateTaskID(spec.TaskID); err != nil {
		return nil, err
	}
	em := newEmitter(spec.OnEvent, spec.TaskID)
	em.freshJournal(filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID))
	saved, _, err := e.buildPlan(ctx, spec, em)
	if err != nil || saved == nil {
		return nil, err
	}
	if _, wErr := writePlanFile(spec.RepoRoot, saved); wErr != nil {
		return saved, wErr
	}
	return saved, nil
}

// writePlanFile пишет план в .fibe/plans/<task_id>.json и возвращает путь.
// Существующий файл перезаписывается: план с тем же --id — новая попытка,
// как повторный fibe run.
func writePlanFile(repoRoot string, saved *planner.Saved) (string, error) {
	path := filepath.Join(repoRoot, ".fibe", "plans", saved.TaskID+".json")
	data, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return path, fmt.Errorf("build plan JSON: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return path, fmt.Errorf("write plan %s: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return path, fmt.Errorf("write plan %s: %w", path, err)
	}
	return path, nil
}

// planPolicy — ограничения плана из конфигурации.
func planPolicy(cfg *config.Config, tc *toolchain.Toolchain) planner.Policy {
	pol := planner.Policy{NoPkgs: tc != nil && tc.Name != "go"}
	if cfg != nil {
		pol.ConfigGateCmd = cfg.GateCmd
	}
	return pol
}

// DoSpec описывает входные параметры fibe do.
type DoSpec struct {
	ReserveModel *string
	PlanSpec     // текст задачи, id, ползунок, конфиг, история, события
	// Plan — готовый план (fibe do --plan); nil — строить планировщиком.
	Plan        *planner.Saved
	GateTimeout time.Duration
	ForceProbes bool
	KeepProbes  *bool
	// Skills и SkillRoots — скиллы прогона (design add-skills-loader §3):
	// имена проверяются до планировщика, триггеры сопоставляются в RunTask.
	Skills     []string
	SkillRoots []skills.Root
	// Sandbox — среда исполнения прогона (design add-sandbox §6): проверяется
	// первым действием, до скиллов и планировщика; nil — машина пользователя.
	Sandbox sandbox.Env
}

// originalRequestHeader — приписка к тексту задачи для модели (не сообщение пользователю).
const originalRequestHeader = "\n\nOriginal wording of the task:\n"

// DoTask выполняет fibe do: план (построенный или из файла) плюс прогон тем
// же движком, что fibe run (design §4). Бюджет платных вызовов: потолок
// режима минус вызовы планировщика; при cheap прогону не достаётся ничего.
func (e *Engine) DoTask(ctx context.Context, spec DoSpec) (*RunReport, error) {
	// Проверка песочницы — первое действие: до скиллов и до планировщика,
	// чтобы отказ не тратил платные вызовы и не оставлял следов прогона.
	if spec.Sandbox != nil {
		if err := CheckSandbox(ctx, spec.Sandbox, spec.Config); err != nil {
			return nil, fmt.Errorf("fibe do: sandbox: %w", err)
		}
	}
	// В песочнице планировщик не читает настройки репозитория (design sandbox-repo-trust §4).
	spec.IgnoreRepoSettings = spec.Sandbox != nil

	// Имена скиллов проверяются до любых затрат: неизвестное имя — ошибка
	// без вызова планировщика и без создания .fibe.
	cat, err := discoverSkills(spec.SkillRoots, spec.Config)
	if err != nil {
		return nil, err
	}
	if err := skills.Resolve(cat, spec.Skills); err != nil {
		return nil, err
	}

	// Набор инструментов — до планировщика и до сохранённого плана: pkgs у не-go
	// отвергается валидатором (swarm-any-language). Ошибка набора у сохранённого
	// плана откладывается: сначала план проверяется по правилам Go, как раньше,
	// чтобы негодный план назывался своей ошибкой.
	// План подпроекта исполняется в этом подпроекте, как fibe run --project;
	// при нескольких подпроектах без плана подпроект выбирает планировщик
	// (swarm-subprojects).
	var tcErr error
	switch {
	case spec.Toolchain != nil:
	case spec.Plan != nil && spec.Plan.Project != "":
		tc, err := projectToolchain(ctx, spec.RepoRoot, spec.BaseRef, spec.Config, spec.Plan.Project)
		if err != nil {
			return nil, err
		}
		spec.Toolchain = &tc
	default:
		tc, err := toolchain.ResolveAt(ctx, spec.RepoRoot, spec.BaseRef, spec.Config)
		var pe *toolchain.ProjectsError
		switch {
		case err == nil:
			spec.Toolchain = &tc
		case spec.Plan != nil:
			tcErr = err
		case errors.As(err, &pe):
		default:
			return nil, err
		}
	}

	planPaid := 0
	planUsage := Usage{}
	var planDetail *UsageDetail
	hasPlanUsage := false
	var saved *planner.Saved
	if spec.Plan != nil {
		// Сохранённый план перепроверяется валидатором и политикой на текущем дереве;
		// идентификатор и ползунок из файла проверяются до любых действий.
		if spec.TaskID == "" && spec.Plan.TaskID != "" {
			if err := ValidateTaskID(spec.Plan.TaskID); err != nil {
				return nil, fmt.Errorf("%w: saved plan: task_id: %w", ErrPlanFailed, err)
			}
		}
		errs := planner.ValidateFor(spec.Plan.Plan, spec.RepoRoot, spec.Toolchain)
		errs = append(errs, planner.CheckPolicy(spec.Plan.Plan, planPolicy(spec.Config, spec.Toolchain))...)
		if len(errs) > 0 {
			msgs := make([]string, 0, len(errs))
			for _, err := range errs {
				msgs = append(msgs, err.Error())
			}
			return nil, fmt.Errorf("%w: saved plan is invalid: %s", ErrPlanFailed, strings.Join(msgs, "; "))
		}
		if tcErr != nil {
			return nil, tcErr
		}
		// Ползунок: spec → файл → balanced; TaskID: spec → файл → t-<время>.
		spec.Request = spec.Plan.Request
		if spec.TaskID == "" {
			spec.TaskID = spec.Plan.TaskID
		}
		if spec.Slider == "" && spec.Plan.Slider != "" {
			spec.Slider = Slider(spec.Plan.Slider)
		}
		saved = spec.Plan
	}
	// Ползунок проверяется всегда: cmdDo подставляет ползунок файла сам,
	// и опечатка вроде "cheap " не должна молча давать потолок balanced.
	if spec.Slider != "" && !validSlider(spec.Slider) {
		return nil, fmt.Errorf("%w: slider %q: allowed: cheap, balanced, quality", ErrPlanFailed, spec.Slider)
	}
	spec.PlanSpec = normalizePlanSpec(spec.PlanSpec)
	if err := ValidateTaskID(spec.TaskID); err != nil {
		return nil, err
	}

	em := newEmitter(spec.OnEvent, spec.TaskID)
	em.freshJournal(filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID))
	ctx, rec := timing.New(ctx, nil, spec.OnTiming)
	rec.EnableLog(filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID))
	defer rec.Close()
	if saved == nil {
		// Проверка текста задачи — на пути построения плана (buildPlan); у сохранённого
		// плана текст роя берётся из plan.Task, пустой Request допустим.
		// .fibe/plans в fibe do не пишется: план живёт в plan.json каталога прогона.
		built, tc, err := e.buildPlan(ctx, spec.PlanSpec, em)
		if err != nil {
			return nil, err
		}
		saved = built
		spec.Toolchain = tc
		planPaid = saved.PaidCalls
		// Счёт планировщика уходит в прогон рядом с PlanPaidCalls: эмиттер
		// прогона начинает с него (design §1).
		planUsage, planDetail = em.snapshotUsage()
		hasPlanUsage = true
	}

	// Текст задачи роя: task плана плюс исходная формулировка.
	taskPrompt := saved.Plan.Task
	if strings.TrimSpace(spec.Request) != "" {
		taskPrompt += originalRequestHeader + spec.Request
	}

	mode, err := spec.Config.Mode(string(spec.Slider))
	if err != nil {
		return nil, err
	}
	runMax := mode.MaxPaidCalls - planPaid
	var rep *RunReport
	switch {
	case spec.Slider == SliderCheap:
		runMax = 0
	case runMax <= 0:
		// RunTask понял бы 0 как «взять умолчание» и дал бы прогону ещё вызовы.
		err = fmt.Errorf("fibe do: the planner used up the paid call ceiling of the %s mode (%d of %d), the run gets none", spec.Slider, planPaid, mode.MaxPaidCalls)
	}
	if err == nil {
		rep, err = e.RunTask(ctx, RunSpec{
			ReserveModel:    spec.ReserveModel,
			TaskID:          spec.TaskID,
			RepoRoot:        spec.RepoRoot,
			TaskPrompt:      taskPrompt,
			BaseRef:         spec.BaseRef,
			GateCmd:         saved.Plan.GateCommandFor(spec.Toolchain),
			Toolchain:       spec.Toolchain,
			GateMode:        gate.Mode(saved.Plan.GateMode),
			Slider:          spec.Slider,
			MaxPaidCalls:    runMax,
			Class:           saved.Plan.Class,
			EntryMode:       "do",
			PlanPaidCalls:   planPaid,
			PlanUsage:       planUsagePtr(hasPlanUsage, planUsage),
			PlanUsageDetail: planDetail,
			Plan:            saved,
			AgentTimeout:    spec.AgentTimeout,
			GateTimeout:     spec.GateTimeout,
			ForceProbes:     spec.ForceProbes,
			KeepProbes:      spec.KeepProbes,
			Skills:          spec.Skills,
			SkillRoots:      spec.SkillRoots,
			Config:          spec.Config,
			Sandbox:         spec.Sandbox,
			OnEvent:         spec.OnEvent,
		})
	}
	if rep == nil && err != nil && planPaid > 0 {
		// Прогон отказал до отчёта, а план уже оплачен: план сохраняется для
		// fibe do --plan, ошибка называет потраченные на него вызовы.
		path, wErr := writePlanFile(spec.RepoRoot, saved)
		if wErr != nil {
			return nil, fmt.Errorf("%w (paid calls for the plan: %d; plan not saved: %v)", err, planPaid, wErr)
		}
		return nil, fmt.Errorf("%w (paid calls for the plan: %d; plan saved: %s — retry without the planner: fibe do --plan %s)", err, planPaid, path, path)
	}
	return rep, err
}

// planUsagePtr — счёт планировщика для RunSpec; nil — планировщика не было.
func planUsagePtr(has bool, u Usage) *Usage {
	if !has {
		return nil
	}
	return &u
}

// taskIDRe — допустимый идентификатор задачи: он становится частью путей
// .fibe/runs/<id>, .fibe/plans/<id>.json и имени ветки fibe/<id>.
var taskIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidateTaskID проверяет идентификатор задачи (правка по ревью 46b8f7f):
// кроме символов — окончания, которые git не принимает в имени ветки (".", ".lock").
func ValidateTaskID(id string) error {
	if !taskIDRe.MatchString(id) || strings.Contains(id, "..") || strings.HasSuffix(id, ".") || strings.HasSuffix(id, ".lock") {
		return fmt.Errorf("invalid task identifier %q: letters, digits and . _ -, starting with a letter or a digit", id)
	}
	return nil
}

func validSlider(s Slider) bool {
	return s == SliderCheap || s == SliderBalanced || s == SliderQuality
}
