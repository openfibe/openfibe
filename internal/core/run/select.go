package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// SelectSpec описывает входные параметры повторного выбора fibe select.
type SelectSpec struct {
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
func (e *Engine) SelectTask(ctx context.Context, spec SelectSpec) (*RunReport, error) {
	t0 := time.Now()
	if spec.RepoRoot == "" {
		return nil, errors.New("RepoRoot обязателен")
	}
	if spec.TaskID == "" {
		return nil, errors.New("TaskID обязателен")
	}
	if spec.AgentTimeout <= 0 {
		spec.AgentTimeout = 20 * time.Minute
	}

	runDir := filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID)
	reportPath := filepath.Join(runDir, "report.json")
	data, err := os.ReadFile(reportPath)
	if err != nil {
		return nil, fmt.Errorf("чтение отчёта %s: %w", reportPath, err)
	}
	report := &RunReport{}
	if err := json.Unmarshal(data, report); err != nil {
		return nil, fmt.Errorf("разбор %s: %w", reportPath, err)
	}

	// 1. fibe select не перевешивает вынесенный all_incomplete и не пересобирает готовую ветку.
	if report.Status != StatusJudgeUnavailable {
		return nil, fmt.Errorf("fibe select %s: прогон находится в статусе %s, а не %s (повторный выбор возможен только при недоступности судьи)", spec.TaskID, report.Status, StatusJudgeUnavailable)
	}

	// 2. Ветка результата не должна существовать.
	repo := gitx.NewRepo(spec.RepoRoot)
	if _, sErr := proc.Run(ctx, spec.RepoRoot, nil, nil, proc.DefaultGracePeriod, "git", "show-ref", "--verify", "--quiet", "refs/heads/fibe/"+spec.TaskID); sErr == nil {
		return nil, fmt.Errorf("fibe select %s: ветка fibe/%s уже существует", spec.TaskID, spec.TaskID)
	}

	// 3. Данных для сборки ветки достаточно и коммит frozenBase ещё жив.
	if strings.TrimSpace(report.BaseSHA) == "" || strings.TrimSpace(report.FrozenSHA) == "" {
		return nil, fmt.Errorf("fibe select %s: в %s нет полей base_sha/frozen_sha — отчёт создан до improve-ux-and-resilience, нужен новый fibe run", spec.TaskID, reportPath)
	}
	if _, cErr := proc.Run(ctx, spec.RepoRoot, nil, nil, proc.DefaultGracePeriod, "git", "rev-parse", "--verify", report.FrozenSHA+"^{commit}"); cErr != nil {
		return nil, fmt.Errorf("fibe select %s: коммит frozen_sha %s не найден в репозитории (возможно, удалён git gc)", spec.TaskID, report.FrozenSHA)
	}

	// 4. Текст задачи: --spec или task.md из каталога прогона.
	taskPrompt := strings.TrimSpace(spec.TaskPrompt)
	if taskPrompt == "" {
		taskBytes, rErr := os.ReadFile(filepath.Join(runDir, "task.md"))
		if rErr != nil {
			return nil, fmt.Errorf("fibe select %s: нет текста задачи: укажите --spec, task.md в %s не найден", spec.TaskID, runDir)
		}
		taskPrompt = strings.TrimSpace(string(taskBytes))
	}
	if taskPrompt == "" {
		return nil, fmt.Errorf("fibe select %s: текст задачи пуст", spec.TaskID)
	}

	// 5. Бюджет платных вызовов: потолок прогона не повышается.
	if report.PaidCalls >= report.MaxPaidCalls {
		return nil, fmt.Errorf("fibe select %s: бюджет платных вызовов исчерпан (paid_calls=%d >= max_paid_calls=%d); потолок fibe select не повышается, перезапустите fibe run или выберите победителя вручную по %s", spec.TaskID, report.PaidCalls, report.MaxPaidCalls, runDir)
	}

	// 6. Кандидаты: только те, на которые ссылается текущий report.json; патчи подгружаем с диска.
	candidates := loadCandidates(report, runDir)
	repairCands := candidateWithPatch(report, runDir)

	// 7. Cross-Family: семейство автора патчей и платный судья из разных семейств.
	_, paidProf, pErr := resolveProfiles(spec.Config, SliderBalanced)
	if pErr != nil {
		return nil, pErr
	}
	authorFamily := ""
	if report.Stand != nil {
		authorFamily = report.Stand.Family
	}
	if authorFamily == "" {
		for _, c := range candidates {
			if c.Lane != config.LanePaid {
				authorFamily = c.Family
				break
			}
		}
	}
	if xErr := swarm.ValidateCrossFamily(authorFamily, paidProf.Family, "judge"); xErr != nil {
		return nil, fmt.Errorf("fibe select %s: %w", spec.TaskID, xErr)
	}

	set := append(append([]swarm.CandidateResult{}, candidates...), repairCands...)
	groups := selector.Deduplicate(set)
	if len(groups) == 0 {
		return nil, fmt.Errorf("fibe select %s: нет зелёных кандидатов — ни один недисквалифицированный патч не подгружен из %s", spec.TaskID, reportPath)
	}

	em := newEmitter(spec.OnEvent, spec.TaskID)

	em.start(StageJudge)
	verdict, err := selector.Judge(ctx, repo, e.exec, selector.JudgeOptions{
		TaskID:       spec.TaskID,
		TaskPrompt:   taskPrompt,
		FrozenBase:   report.FrozenSHA,
		AuthorFamily: authorFamily,
		JudgeProfile: paidProf,
		Groups:       groups,
		Timeout:      spec.AgentTimeout,
	})
	report.PaidCalls++
	if err != nil {
		if errors.Is(err, selector.ErrAgentUnavailable) {
			// Судья снова недоступен: статус не меняется, сохранённые патчи остаются нетронутыми.
			report.Status = StatusJudgeUnavailable
			report.JudgeUnavailable = err.Error()
			report.Error = ""
			report.WallSeconds = time.Since(t0).Seconds()
			if sErr := saveArtifacts(report); sErr != nil {
				return report, fmt.Errorf("сохранение артефактов прогона: %w", sErr)
			}
			em.taskDone(report.Status, report.JudgeUnavailable)
			return report, nil
		}
		report.Error = err.Error()
		report.WallSeconds = time.Since(t0).Seconds()
		_ = saveArtifacts(report)
		em.taskDone(report.Status, err.Error())
		return report, err
	}

	// Судья ответил: причина недоступности больше неактуальна.
	report.JudgeUnavailable = ""
	report.Error = ""
	report.Judge = verdict
	report.Probes = nil

	switch verdict.Verdict {
	case "winner":
		var repairPtr *swarm.CandidateResult
		if len(repairCands) > 0 {
			repairPtr = &repairCands[0]
		}
		winner, ok := findCandidateByIndex(candidates, repairPtr, nil, verdict.WinnerIndex)
		if !ok {
			wErr := fmt.Errorf("кандидат-победитель #%d не найден среди сохранённых патчей", verdict.WinnerIndex)
			report.Error = wErr.Error()
			report.WallSeconds = time.Since(t0).Seconds()
			_ = saveArtifacts(report)
			em.taskDone(report.Status, wErr.Error())
			return report, wErr
		}
		em.start(StageBranch)
		branch, commits, bErr := repo.CreateResultBranch(ctx, gitx.ResultBranchOptions{
			TaskID:      spec.TaskID,
			BaseCommit:  report.BaseSHA,
			FrozenBase:  report.FrozenSHA,
			WinnerPatch: winner.Patch,
		})
		if bErr != nil {
			report.Error = bErr.Error()
			report.WallSeconds = time.Since(t0).Seconds()
			_ = saveArtifacts(report)
			em.taskDone(report.Status, bErr.Error())
			return report, bErr
		}
		report.Branch = branch
		report.BranchCommits = commits
		report.WinnerIndex = winner.Index
		report.AuthorFamily = winner.Family
		report.Status = StatusReadyForReview
	case "all_incomplete":
		report.Status = StatusNeedsHuman
	default:
		vErr := fmt.Errorf("некорректный verdict судьи: %q", verdict.Verdict)
		report.Error = vErr.Error()
		report.WallSeconds = time.Since(t0).Seconds()
		_ = saveArtifacts(report)
		em.taskDone(report.Status, vErr.Error())
		return report, vErr
	}

	report.WallSeconds = time.Since(t0).Seconds()
	if err := saveArtifacts(report); err != nil {
		return report, fmt.Errorf("сохранение артефактов прогона: %w", err)
	}
	em.taskDone(report.Status, "")
	return report, nil
}

// loadCandidates подгружает патчи и выводы гейта in-place в кандидатов отчёта
// (иначе saveArtifacts затёр бы c*.patch пустыми строками) и возвращает
// зелёных недисквалифицированных кандидатов.
func loadCandidates(report *RunReport, runDir string) []swarm.CandidateResult {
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
		out = append(out, *c)
	}
	return out
}

// candidateWithPatch возвращает repair-кандидата с подгруженным патчем, но только
// если на него ссылается текущий report.json (устаревший repair1.patch не подхватывается).
func candidateWithPatch(report *RunReport, runDir string) []swarm.CandidateResult {
	if report.Repair == nil {
		return nil
	}
	rep := report.Repair
	if !rep.GatePassed || rep.DQ != "" {
		return nil
	}
	patch, rErr := os.ReadFile(filepath.Join(runDir, "repair1.patch"))
	if rErr != nil {
		return nil
	}
	rep.Patch = string(patch)
	if log, lErr := os.ReadFile(filepath.Join(runDir, "repair1.gate.log")); lErr == nil {
		rep.GateOutput = string(log)
	}
	return []swarm.CandidateResult{*rep}
}
