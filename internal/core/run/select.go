package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/scheduler"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// ErrArtifactMismatch — файл каталога прогона не совпадает с контрольной суммой
// в report.json: он от другого прогона или повреждён; fibe select не вызывает судью.
var ErrArtifactMismatch = errors.New("run directory file does not match report.json")

// SelectLimit задаёт предел и неизменные входы повтора из истории чата.
// Не доверяем повторно прочитанным условиям запуска из report.json.
type SelectLimit struct {
	Base, Frozen            string
	Slider                  Slider
	Paid, Reserved, Planner int
	Gate                    RecoveryGate
	Sums                    map[string]string
}

func (l SelectLimit) check(id string, rep *RunReport) error {
	if rep.TaskID != id || rep.BaseSHA != l.Base || rep.FrozenSHA != l.Frozen || rep.Slider != l.Slider ||
		rep.GateCmd != l.Gate.Command || time.Duration(rep.GateTimeoutSec*float64(time.Second)) != l.Gate.Timeout ||
		!reflect.DeepEqual(rep.Sandbox, l.Gate.Sandbox) || !maps.Equal(rep.ArtifactSHA256, l.Sums) {
		return fmt.Errorf("check saved run %s: inputs changed since the original run", id)
	}
	if l.Planner < 0 || l.Paid < l.Planner || rep.PlanPaidCalls != l.Planner || rep.PaidCalls != l.Paid-l.Planner ||
		l.Reserved <= 0 || rep.MaxPaidCalls <= rep.PaidCalls || rep.MaxPaidCalls-rep.PaidCalls != l.Reserved {
		return fmt.Errorf("check saved run %s: paid call budget does not match the reservation", id)
	}
	return nil
}

// SelectSpec описывает входные параметры повторного выбора fibe select.
type SelectSpec struct {
	Limit        *SelectLimit
	RepoRoot     string
	TaskID       string
	TaskPrompt   string // переопределение (--spec); пусто — task.md из RunDir
	AgentTimeout time.Duration
	Config       *config.Config
	OnEvent      func(Event)
}

// SelectTask допрогоняет выбор для прогона со статусом JUDGE_UNAVAILABLE:
// вызывает только кросс-семейного судью по патчам, сохранённым в каталоге прогона,
// и при winner собирает ветку fibe/<task-id> без зондов, repair(1) и эскалации.
// Потолок MaxPaidCalls прогона не повышается (D-009 без исключений).
// При непустом отчёте строка журнала обновляется (отказы до судьи журнал не трогают).
func (e *Engine) SelectTask(ctx context.Context, spec SelectSpec) (*RunReport, error) {
	report, err := e.selectTask(ctx, spec)
	if report != nil {
		e.recordJournal(ctx, report, spec.RepoRoot)
	}
	return report, err
}

// selectTask выполняет выбор без записи в журнал (тело SelectTask до add-journal-store).
func (e *Engine) selectTask(ctx context.Context, spec SelectSpec) (*RunReport, error) {
	if spec.RepoRoot == "" {
		return nil, errors.New("RepoRoot is required")
	}
	if spec.TaskID == "" {
		return nil, errors.New("TaskID is required")
	}
	if spec.AgentTimeout <= 0 {
		spec.AgentTimeout = 20 * time.Minute
	}

	runDir := filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID)
	reportPath := filepath.Join(runDir, "report.json")
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return nil, fmt.Errorf("read report %s: %w", reportPath, err)
	}
	report := &RunReport{}
	if err := json.Unmarshal(data, report); err != nil {
		return nil, fmt.Errorf("parse %s: %w", reportPath, err)
	}
	// Каталог записи — тот, из которого прочитан отчёт: иначе после переноса
	// репозитория отчёт уходил бы по старому пути и потолок MaxPaidCalls обходился.
	report.RunDir = runDir
	if spec.Limit != nil {
		if err := spec.Limit.check(spec.TaskID, report); err != nil {
			return nil, err
		}
		report.RecoveryGate = spec.Limit.Gate
	}

	// 1. fibe select не перевешивает вынесенный all_incomplete и не пересобирает готовую ветку.
	if report.Status != StatusJudgeUnavailable {
		return nil, fmt.Errorf("fibe select %s: the run is in status %s, not %s (reselection is possible only when the judge was unavailable)", spec.TaskID, report.Status, StatusJudgeUnavailable)
	}
	// fibe select пишет отчёт и логи в .fibe/runs и без рабочей копии: ссылку
	// .fibe из коммита репозитория проверяем до первой записи (design
	// untrusted-repo-edges §1).
	repo := gitx.NewRepoShared(spec.RepoRoot, e.WorktreeLocks())
	if err := repo.CheckFibeDir(ctx); err != nil {
		return nil, fmt.Errorf("fibe select %s: %w", spec.TaskID, err)
	}
	// Прогон был в песочнице: доверие к конфигу репозитория и пустые источники
	// у судьи (design sandbox-repo-trust §3–§4); сама песочница select'у не нужна.
	if report.Sandbox != nil {
		if err := CheckRepoTrust(ctx, spec.Config); err != nil {
			return nil, fmt.Errorf("fibe select %s: sandbox: %w", spec.TaskID, err)
		}
	}

	// 2. Ветка результата не должна существовать.
	if _, sErr := gitx.Run(ctx, spec.RepoRoot, nil, nil, "show-ref", "--verify", "--quiet", "refs/heads/fibe/"+spec.TaskID); sErr == nil {
		return nil, fmt.Errorf("fibe select %s: branch fibe/%s already exists", spec.TaskID, spec.TaskID)
	}

	// 3. Данных для сборки ветки достаточно и коммит frozenBase ещё жив.
	if strings.TrimSpace(report.BaseSHA) == "" || strings.TrimSpace(report.FrozenSHA) == "" {
		return nil, fmt.Errorf("fibe select %s: %s has no base_sha/frozen_sha fields — the report was created before improve-ux-and-resilience, a new fibe run is required", spec.TaskID, reportPath)
	}
	if _, cErr := gitx.Run(ctx, spec.RepoRoot, nil, nil, "rev-parse", "--verify", report.FrozenSHA+"^{commit}"); cErr != nil {
		return nil, fmt.Errorf("fibe select %s: frozen_sha commit %s not found in the repository (possibly removed by git gc)", spec.TaskID, report.FrozenSHA)
	}

	// 4. Текст задачи: --spec или task.md из каталога прогона.
	taskPrompt := strings.TrimSpace(spec.TaskPrompt)
	if taskPrompt == "" {
		taskBytes, rErr := os.ReadFile(filepath.Join(runDir, "task.md"))
		if rErr != nil {
			return nil, fmt.Errorf("fibe select %s: no task text: pass --spec, task.md not found in %s", spec.TaskID, runDir)
		}
		// Сырые байты task.md сверяются до TrimSpace: те же байты, что уйдут судье.
		if vErr := verifyArtifact(report, "task.md", taskBytes); vErr != nil {
			return nil, fmt.Errorf("fibe select %s: %w; pass --spec with the task text or rerun fibe run", spec.TaskID, vErr)
		}
		taskPrompt = strings.TrimSpace(string(taskBytes))
	}
	if taskPrompt == "" {
		return nil, fmt.Errorf("fibe select %s: task text is empty", spec.TaskID)
	}

	// 5. Бюджет платных вызовов: потолок прогона не повышается.
	if report.PaidCalls >= report.MaxPaidCalls {
		return nil, fmt.Errorf("fibe select %s: paid call budget is exhausted (paid_calls=%d >= max_paid_calls=%d); fibe select does not raise the ceiling, rerun fibe run or pick the winner by hand using %s", spec.TaskID, report.PaidCalls, report.MaxPaidCalls, runDir)
	}

	// 6. Кандидаты: только те, на которые ссылается текущий report.json; патчи подгружаем с диска.
	candidates, cErr := loadCandidates(report, runDir)
	if cErr != nil {
		return nil, fmt.Errorf("fibe select %s: %w", spec.TaskID, cErr)
	}
	// Непригодный repair-кандидат — отдельная ошибка с упоминанием repair до вызова
	// судьи, а не общий отказ «нет зелёных кандидатов» (design.md §6, «Исходы»).
	repairCands, repErr := candidateWithPatch(report, runDir)
	if repErr != nil {
		return nil, fmt.Errorf("fibe select %s: %w", spec.TaskID, repErr)
	}

	// 7. Cross-Family: семейство автора патчей и судья из разных семейств.
	// Судья — профиль judge режима прогона; у отчёта без судьи (cheap) и
	// без ползунка — как прежде, режима balanced.
	judgeMode := report.Slider
	if judgeMode != SliderQuality {
		judgeMode = SliderBalanced
	}
	mode, mErr := spec.Config.Mode(string(judgeMode))
	if mErr != nil {
		return nil, fmt.Errorf("fibe select %s: %w", spec.TaskID, mErr)
	}
	judgeProf, pErr := judgeProfile(spec.Config, judgeMode)
	if pErr != nil {
		return nil, pErr
	}
	authorFamily := ""
	if report.Stand != nil {
		authorFamily = report.Stand.Family
	}
	if authorFamily == "" && len(report.Candidates) > 0 {
		authorFamily = report.Candidates[0].Family // первый кандидат всегда локальный
	}
	if xErr := swarm.ValidateCrossFamily(authorFamily, judgeProf.Family, "judge"); xErr != nil {
		return nil, fmt.Errorf("fibe select %s: %w", spec.TaskID, xErr)
	}

	// Набор для судьи: если repair существует, судится только repair-кандидат
	// (повторный судья не должен перевешивать уже вынесенный all_incomplete по кандидатам роя);
	// иначе — кандидаты семейства автора: патч платного семейства судье не передаётся (Cross-Family).
	judgeSet := localCandidates(candidates, authorFamily)
	if report.Repair != nil {
		judgeSet = repairCands
	}
	groups := selector.Deduplicate(judgeSet)
	if len(groups) == 0 {
		return nil, fmt.Errorf("fibe select %s: no green candidates — no non-disqualified patch was loaded from %s", spec.TaskID, reportPath)
	}

	em := newEmitter(spec.OnEvent, spec.TaskID)
	em.session = scheduler.From(ctx)
	em.previousGeneration = report.Generation
	em.journal(report.RunDir)
	em.seedPaid(report.PlanPaidCalls + report.PaidCalls)
	// Отчёт со счётом — эмиттер продолжает его; отчёт без счёта (прежняя версия)
	// счёта не заводит: событий run_usage и поля usage не появляется.
	if report.Usage != nil {
		em.seedUsage(*report.Usage)
		if report.UsageDetail != nil {
			em.seedUsageDetail(*report.UsageDetail)
		}
	} else {
		em.disableUsage()
	}

	em.startAgent(StageJudge, judgeProf)
	verdict, err := selector.Judge(ctx, repo, e.exec, selector.JudgeOptions{
		TaskID:             spec.TaskID,
		TaskPrompt:         taskPrompt,
		FrozenBase:         report.FrozenSHA,
		AuthorFamily:       authorFamily,
		JudgeProfile:       judgeProf,
		Groups:             groups,
		Timeout:            spec.AgentTimeout,
		IgnoreRepoSettings: report.Sandbox != nil,
		OnExecResult:       em.execTokens(),
		UsageSink:          em.usageSink(),
	})
	em.spend(&report.PaidCalls)
	em.judgeUsage(verdict)
	// Прерывание до ответа судьи не меняет состояние прогона (D-012): статус остаётся
	// JUDGE_UNAVAILABLE, начатый платный вызов учтён, повторный fibe select возможен.
	if err != nil && ctx.Err() != nil {
		report.Status = StatusJudgeUnavailable
		report.JudgeUnavailable = fmt.Sprintf("interrupted: the judge call did not finish (%v)", ctx.Err())
		report.Error = ""
		interrupted := fmt.Errorf("fibe select %s interrupted: %w", spec.TaskID, ctx.Err())
		if ret := saveStamped(em, saveSelectArtifacts, report, interrupted); errors.Is(ret, ErrSaveArtifacts) {
			// Сбой записи: task_done несёт текст возвращённой ошибки (прерывание + сбой сохранения).
			em.taskDone(report.Status, ret.Error())
			return report, ret
		}
		em.taskDone(report.Status, report.JudgeUnavailable)
		return report, interrupted
	}
	if err != nil {
		if errors.Is(err, selector.ErrAgentUnavailable) {
			// Судья снова недоступен: статус не меняется, сохранённые патчи остаются нетронутыми.
			report.Status = StatusJudgeUnavailable
			report.JudgeUnavailable = err.Error()
			report.Error = ""
			if ret := saveStamped(em, saveSelectArtifacts, report, nil); errors.Is(ret, ErrSaveArtifacts) {
				// Сбой записи делает штатный исход ошибкой: task_done несёт ошибку сохранения.
				em.taskDone(report.Status, ret.Error())
				return report, ret
			}
			em.taskDone(report.Status, report.JudgeUnavailable)
			return report, nil
		}
		// Некорректный ответ доступного судьи (не JSON, неизвестная метка,
		// неизвестный вердикт) — ошибка выполнения и NEEDS_HUMAN, как в RunTask:
		// оплаченный ответ не должен вести к повторным платным fibe select
		// (design.md §6, «Исходы»; specs/cli-run, «Сбой после ответа судьи»).
		report.Status = StatusNeedsHuman
		report.JudgeUnavailable = ""
		report.Error = err.Error()
		// saveJoin при сбое записи присоединяет её к err; task_done несёт текст возвращённой ошибки.
		if ret := saveStamped(em, saveSelectArtifacts, report, err); errors.Is(ret, ErrSaveArtifacts) {
			em.taskDone(report.Status, ret.Error())
			return report, ret
		}
		em.taskDone(report.Status, err.Error())
		return report, err
	}

	// Судья ответил: причина недоступности больше неактуальна.
	// Данные исходного прогона (матрица зондов probes и wall_sec) сохраняются.
	report.JudgeUnavailable = ""
	report.Error = ""
	report.Judge = verdict
	// Любой сбой после ответа судьи (победитель не найден, сборка ветки упала,
	// некорректный вердикт) выводит прогон в NEEDS_HUMAN: оплаченный ответ судьи
	// не должен вести к повторным платным fibe select (design.md §6, «Исходы»).
	// Успешный winner ниже перезаписывает статус на READY_FOR_REVIEW.
	report.Status = StatusNeedsHuman

	switch verdict.Verdict {
	case "winner":
		var repairPtr *swarm.CandidateResult
		if len(repairCands) > 0 {
			repairPtr = &repairCands[0]
		}
		winner, ok := findCandidateByIndex(candidates, repairPtr, nil, verdict.WinnerIndex)
		if !ok {
			wErr := fmt.Errorf("winner candidate #%d not found among the saved patches", verdict.WinnerIndex)
			report.Error = wErr.Error()
			// saveJoin при сбое записи присоединяет её к wErr; task_done несёт текст возвращённой ошибки.
			if ret := saveStamped(em, saveSelectArtifacts, report, wErr); errors.Is(ret, ErrSaveArtifacts) {
				em.taskDone(report.Status, ret.Error())
				return report, ret
			}
			em.taskDone(report.Status, wErr.Error())
			return report, wErr
		}
		em.start(StageBranch)
		branch, commits, bErr := repo.CreateResultBranch(ctx, gitx.ResultBranchOptions{
			Published:   func(branch, sha string) { report.BranchSHA = sha },
			TaskID:      spec.TaskID,
			BaseCommit:  report.BaseSHA,
			FrozenBase:  report.FrozenSHA,
			WinnerPatch: winner.Patch,
		})
		if bErr != nil {
			report.Error = bErr.Error()
			// saveJoin при сбое записи присоединяет её к bErr; task_done несёт текст возвращённой ошибки.
			if ret := saveStamped(em, saveSelectArtifacts, report, bErr); errors.Is(ret, ErrSaveArtifacts) {
				em.taskDone(report.Status, ret.Error())
				return report, ret
			}
			em.taskDone(report.Status, bErr.Error())
			return report, bErr
		}
		report.Branch = branch
		report.BranchCommits = commits
		report.WinnerIndex = winner.Index
		report.AuthorFamily = winner.Family
		report.Status = StatusReadyForReview
		// Ревьюеры — режима прогона, как и судья (advisory-reviewers).
		if err := e.reviewWinner(ctx, repo, report, em, reviewInput{
			names:              mode.Reviewers,
			mode:               mode,
			config:             spec.Config,
			taskPrompt:         taskPrompt,
			patch:              winner.Patch,
			agentTimeout:       spec.AgentTimeout,
			ignoreRepoSettings: report.Sandbox != nil,
			save:               saveSelectArtifacts,
		}); err != nil {
			em.taskDone(report.Status, err.Error())
			return report, err
		}
	case "all_incomplete":
		report.Status = StatusNeedsHuman
	default:
		vErr := fmt.Errorf("invalid judge verdict: %q", verdict.Verdict)
		report.Error = vErr.Error()
		// saveJoin при сбое записи присоединяет её к vErr; task_done несёт текст возвращённой ошибки.
		if ret := saveStamped(em, saveSelectArtifacts, report, vErr); errors.Is(ret, ErrSaveArtifacts) {
			em.taskDone(report.Status, ret.Error())
			return report, ret
		}
		em.taskDone(report.Status, vErr.Error())
		return report, vErr
	}

	if ret := saveStamped(em, saveSelectArtifacts, report, nil); errors.Is(ret, ErrSaveArtifacts) {
		em.taskDone(report.Status, ret.Error())
		return report, ret
	}
	em.taskDone(report.Status, "")
	return report, nil
}

// saveSelectArtifacts записывает в каталог прогона только report.json и judge.json
// (если вердикт есть): патчи, логи гейта, raw-выводы и task.md fibe select не трогает
// ни при каком исходе (design.md §6). judge.json пишется через writeOrRemove: сбой его
// записи объединяется с ошибкой report.json и возвращается как ошибка сохранения;
// report.json пишется в любом случае.
func saveSelectArtifacts(rep *RunReport) error {
	if rep.RunDir == "" {
		return nil
	}
	if err := os.MkdirAll(rep.RunDir, 0o755); err != nil {
		return err
	}
	var errs []error
	if rep.Judge != nil {
		jBytes, err := json.MarshalIndent(rep.Judge, "", "  ")
		if err == nil {
			if wErr := writeOrRemove(filepath.Join(rep.RunDir, "judge.json"), jBytes); wErr != nil {
				errs = append(errs, wErr)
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

// verifyArtifact сверяет содержимое data файла name с report.ArtifactSHA256.
// Отчёт без карты (создан до контрольных сумм) не сверяется.
func verifyArtifact(report *RunReport, name string, data []byte) error {
	if len(report.ArtifactSHA256) == 0 {
		return nil
	}
	sum, ok := report.ArtifactSHA256[name]
	if !ok {
		return fmt.Errorf("%w: %s — no checksum in artifact_sha256", ErrArtifactMismatch, name)
	}
	if sha256Hex(data) != sum {
		return fmt.Errorf("%w: %s — SHA-256 does not match (the file belongs to another run or is corrupted)", ErrArtifactMismatch, name)
	}
	return nil
}

// loadCandidates подгружает патчи и выводы гейта in-place в кандидатов отчёта
// (Patch у CandidateResult не сериализуется, для судьи и сборки ветки нужен текст патча)
// и возвращает зелёных недисквалифицированных кандидатов. Контрольные суммы патчей
// сверяются только у кандидатов, которые попадут в возвращаемый список, в порядке
// report.Candidates, и при repair-кандидате тоже, хотя судья тогда получает только его:
// несовпадение значит, что отчёт и файлы из разных прогонов. Возвращается первая ошибка сверки.
func loadCandidates(report *RunReport, runDir string) ([]swarm.CandidateResult, error) {
	out := make([]swarm.CandidateResult, 0, len(report.Candidates))
	for i := range report.Candidates {
		c := &report.Candidates[i]
		prefix := fmt.Sprintf("c%d", c.Index)
		patch, pErr := os.ReadFile(filepath.Join(runDir, prefix+".patch"))
		if pErr != nil {
			continue
		}
		c.Patch = string(patch)
		if log, lErr := os.ReadFile(filepath.Join(runDir, prefix+".gate.log")); lErr == nil {
			c.GateOutput = string(log)
		}
		if !c.GatePassed || c.DQ != "" {
			continue
		}
		if vErr := verifyArtifact(report, prefix+".patch", patch); vErr != nil {
			return nil, vErr
		}
		out = append(out, *c)
	}
	return out, nil
}

// candidateWithPatch возвращает repair-кандидата с подгруженным патчем, но только
// если на него ссылается текущий report.json (устаревший repair1.patch не подхватывается).
// При report.Repair != nil и непригодном repair-кандидате (гейт не зелёный,
// дисквалификация или нечитаемый repair1.patch) возвращает ошибку с упоминанием
// repair — до вызова судьи (design.md §6, «Исходы»).
func candidateWithPatch(report *RunReport, runDir string) ([]swarm.CandidateResult, error) {
	if report.Repair == nil {
		return nil, nil
	}
	rep := report.Repair
	if !rep.GatePassed {
		return nil, errors.New("repair candidate is not green (the repair gate did not pass), reselection by it is impossible")
	}
	if rep.DQ != "" {
		return nil, fmt.Errorf("repair candidate is disqualified: %s", rep.DQ)
	}
	patch, rErr := os.ReadFile(filepath.Join(runDir, "repair1.patch"))
	if rErr != nil {
		return nil, fmt.Errorf("cannot read patch repair1.patch: %w", rErr)
	}
	if vErr := verifyArtifact(report, "repair1.patch", patch); vErr != nil {
		return nil, vErr
	}
	rep.Patch = string(patch)
	if log, lErr := os.ReadFile(filepath.Join(runDir, "repair1.gate.log")); lErr == nil {
		rep.GateOutput = string(log)
	}
	return []swarm.CandidateResult{*rep}, nil
}
