// Package run — композиционный корень и фасад запуска задачи (fibe run) и
// диагностики стенда (fibe doctor). Вся бизнес-логика возвращает типизированные
// структуры без CLI/ANSI-рендеринга.
package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/stand"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Status отражает итоговый статус прогона задачи.
type Status string

const (
	StatusReadyForReview         Status = "READY_FOR_REVIEW"
	StatusReadyForReviewUnjudged Status = "READY_FOR_REVIEW_UNJUDGED"
	StatusNeedsHuman             Status = "NEEDS_HUMAN"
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
	TaskID           string
	RepoRoot         string
	TaskPrompt       string
	BaseRef          string
	GateCmd          string
	GateMode         gate.Mode
	FrozenTests      []string
	Slider           Slider
	N                int
	ForceProbes      bool
	KeepProbes       *bool
	IsolatedSnapshot bool
	AgentTimeout     time.Duration
	GateTimeout      time.Duration
	Config           *config.Config
}

// RunReport — типизированный отчёт о прогоне задачи (сохраняется в report.json и отдаётся CLI/GUI).
type RunReport struct {
	TaskID         string                  `json:"task_id"`
	Status         Status                  `json:"status"`
	Branch         string                  `json:"branch,omitempty"`
	BranchCommits  int                     `json:"branch_commits,omitempty"`
	Slider         Slider                  `json:"slider"`
	GateMode       gate.Mode               `json:"gate_mode"`
	GateCmd        string                  `json:"gate_cmd"`
	Stand          *stand.ProbeResult      `json:"stand,omitempty"`
	Candidates     []swarm.CandidateResult `json:"candidates"`
	Repair         *swarm.CandidateResult  `json:"repair,omitempty"`
	Probes         *selector.ProbeMatrix   `json:"probes,omitempty"`
	Judge          *selector.JudgeVerdict  `json:"judge,omitempty"`
	WinnerIndex    int                     `json:"winner_index,omitempty"`
	PaidCalls      int                     `json:"paid_calls"`
	LocalInTokens  int                     `json:"local_in_tokens"`
	LocalOutTokens int                     `json:"local_out_tokens"`
	WallSeconds    float64                 `json:"wall_sec"`
	RunDir         string                  `json:"run_dir"`
	Error          string                  `json:"error,omitempty"`
}

// Engine объединяет зависимости через явный ручной DI (композиционный корень).
type Engine struct {
	exec   executor.Executor
	prober StandProber
}

// NewEngine создаёт Engine с явной передачей зависимостей.
func NewEngine(exec executor.Executor, prober StandProber) *Engine {
	if exec == nil {
		exec = executor.NewCLIExecutor("")
	}
	if prober == nil {
		prober = stand.NewClient(nil)
	}
	return &Engine{exec: exec, prober: prober}
}

// RunTask выполняет полный цикл fibe run:
// preflight стенда -> валидация Cross-Family -> frozenBase + RED гейт -> best_of_n ->
// селектор (зонды + judge) -> repair(1) при необходимости -> ветка fibe/<id> + артефакты.
func (e *Engine) RunTask(ctx context.Context, spec RunSpec) (*RunReport, error) {
	t0 := time.Now()
	if spec.RepoRoot == "" {
		return nil, errors.New("RepoRoot обязателен")
	}
	if strings.TrimSpace(spec.TaskPrompt) == "" {
		return nil, errors.New("текст задачи (--spec) пуст")
	}
	if spec.TaskID == "" {
		spec.TaskID = fmt.Sprintf("t-%s", time.Now().Format("20060102-150405"))
	}
	if spec.Slider == "" {
		spec.Slider = SliderBalanced
	}
	if spec.GateMode == "" {
		spec.GateMode = gate.ModeRedGreen
	}
	if spec.GateCmd == "" && spec.Config != nil {
		spec.GateCmd = spec.Config.GateCmd
	}
	if spec.GateCmd == "" {
		spec.GateCmd = "go build ./... && go vet ./... && go test -count=1 ./..."
	}
	if spec.N <= 0 {
		if spec.Slider == SliderCheap {
			spec.N = 2
		} else {
			spec.N = 3
		}
	}
	if spec.GateTimeout <= 0 {
		spec.GateTimeout = 5 * time.Minute
	}
	if spec.AgentTimeout <= 0 {
		spec.AgentTimeout = 20 * time.Minute
	}

	localProf, paidProf, err := resolveProfiles(spec.Config, spec.Slider)
	if err != nil {
		return nil, err
	}

	// 1. Автоопределение активной модели локального стенда.
	var probeRes *stand.ProbeResult
	optimalJobs := localProf.OptimalJobs
	if localProf.Kind == config.KindLocalStand {
		probeRes, err = e.prober.Probe(ctx, localProf)
		if err != nil {
			return nil, fmt.Errorf("опрос локального стенда: %w", err)
		}
		localProf.Model = probeRes.ModelID
		if probeRes.Family != "" {
			localProf.Family = probeRes.Family
		}
		optimalJobs = probeRes.OptimalJobs
	}
	if optimalJobs <= 0 {
		optimalJobs = 1
	}

	// 2. Валидация Cross-Family Rule ДО создания worktree и расхода токенов.
	if spec.Slider != SliderCheap {
		if err := swarm.ValidateCrossFamily(localProf.Family, paidProf.Family, "judge"); err != nil {
			return nil, err
		}
	}

	repo := gitx.NewRepo(spec.RepoRoot)
	baseSHA, frozenSHA, err := repo.PrepareFrozenBase(ctx, spec.TaskID, spec.BaseRef, spec.FrozenTests)
	if err != nil {
		return nil, fmt.Errorf("подготовка frozenBase: %w", err)
	}

	// 3. Предполётная проверка гейта (RED для red_green, GREEN для regression) и SHA-256 манифест.
	preWS, err := repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{
		TaskID:           spec.TaskID,
		Name:             "preflight",
		BaseCommit:       frozenSHA,
		IsolatedSnapshot: spec.IsolatedSnapshot,
	})
	if err != nil {
		return nil, fmt.Errorf("создание preflight worktree: %w", err)
	}
	manifest, mErr := gate.BuildManifest(preWS.Path, spec.FrozenTests)
	if mErr != nil {
		_ = preWS.Cleanup(context.Background())
		return nil, fmt.Errorf("построение SHA-256 манифеста: %w", mErr)
	}
	if _, pErr := gate.Preflight(ctx, preWS.Path, spec.GateMode, spec.GateCmd, spec.GateTimeout); pErr != nil {
		_ = preWS.Cleanup(context.Background())
		return nil, fmt.Errorf("предполётная проверка гейта: %w", pErr)
	}
	_ = preWS.Cleanup(context.Background())

	report := &RunReport{
		TaskID:   spec.TaskID,
		Status:   StatusNeedsHuman,
		Slider:   spec.Slider,
		GateMode: spec.GateMode,
		GateCmd:  spec.GateCmd,
		Stand:    probeRes,
		RunDir:   filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID),
	}

	// 4. Прогон роя best_of_n.
	swarmOpts := swarm.BestOfNOptions{
		TaskID:           spec.TaskID,
		TaskPrompt:       spec.TaskPrompt,
		FrozenBase:       frozenSHA,
		Manifest:         manifest,
		GateMode:         spec.GateMode,
		GateCmd:          spec.GateCmd,
		GateTimeout:      spec.GateTimeout,
		LocalProfile:     localProf,
		N:                spec.N,
		OptimalJobs:      optimalJobs,
		AgentTimeout:     spec.AgentTimeout,
		IsolatedSnapshot: spec.IsolatedSnapshot,
	}
	if spec.Slider == SliderQuality {
		p := paidProf
		swarmOpts.ExtraPaidProfile = &p
		report.PaidCalls++
	}

	runner := swarm.NewRunner(repo, e.exec)
	candidates, err := runner.RunBestOfN(ctx, swarmOpts)
	report.Candidates = candidates
	for _, c := range candidates {
		if c.Lane != config.LanePaid {
			report.LocalInTokens += c.InputTokens
			report.LocalOutTokens += c.OutputTokens
		}
	}
	if err != nil {
		report.Error = err.Error()
		report.WallSeconds = time.Since(t0).Seconds()
		_ = saveArtifacts(report)
		return report, err
	}

	// 5. Отбор победителя (+ слепые зонды + judge) и при необходимости repair(1).
	groups := selector.Deduplicate(candidates)
	var verdict *selector.JudgeVerdict
	var probes *selector.ProbeMatrix

	if len(groups) > 0 {
		if spec.Slider == SliderCheap {
			verdict, err = selector.SelectCheap(candidates)
			if err != nil {
				report.Error = err.Error()
				report.WallSeconds = time.Since(t0).Seconds()
				_ = saveArtifacts(report)
				return report, err
			}
		} else {
			greenList := make([]swarm.CandidateResult, 0, len(groups))
			for _, g := range groups {
				greenList = append(greenList, g.Representative)
			}
			if selector.ShouldRunProbes(string(spec.Slider), spec.ForceProbes, greenList) {
				probes, err = selector.RunBlindProbes(ctx, repo, e.exec, selector.ProbeOptions{
					TaskID:       spec.TaskID,
					TaskPrompt:   spec.TaskPrompt,
					FrozenBase:   frozenSHA,
					AuthorFamily: localProf.Family,
					ProbeProfile: paidProf,
					Groups:       groups,
					Timeout:      spec.AgentTimeout,
					GateTimeout:  spec.GateTimeout,
				})
				report.PaidCalls++
				if err != nil {
					report.Error = err.Error()
					report.WallSeconds = time.Since(t0).Seconds()
					_ = saveArtifacts(report)
					return report, err
				}
				report.Probes = probes
			}

			verdict, err = selector.Judge(ctx, repo, e.exec, selector.JudgeOptions{
				TaskID:       spec.TaskID,
				TaskPrompt:   spec.TaskPrompt,
				FrozenBase:   frozenSHA,
				AuthorFamily: localProf.Family,
				JudgeProfile: paidProf,
				Groups:       groups,
				Probes:       probes,
				Timeout:      spec.AgentTimeout,
			})
			report.PaidCalls++
			if err != nil {
				report.Error = err.Error()
				report.WallSeconds = time.Since(t0).Seconds()
				_ = saveArtifacts(report)
				return report, err
			}
		}
	}

	// 6. Локальный дожим repair(1), если 0 зелёных ИЛИ judge вернул all_incomplete.
	needRepair := len(groups) == 0 || (verdict != nil && verdict.Verdict == "all_incomplete")
	if needRepair {
		seedPatch, feedback := buildRepairInput(candidates, verdict)
		rep, rErr := runner.RunRepair(ctx, swarm.RepairOptions{
			Base:      swarmOpts,
			SeedPatch: seedPatch,
			Feedback:  feedback,
		})
		if rErr == nil {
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
						Summary:     "режим --cheap (UNJUDGED): repair(1) прошёл гейт",
					}
				} else {
					repGroups := []selector.UniqueGroup{{Label: "A", Representative: rep, MemberIndices: []int{rep.Index}}}
					verdict, err = selector.Judge(ctx, repo, e.exec, selector.JudgeOptions{
						TaskID:       spec.TaskID + "-repair",
						TaskPrompt:   spec.TaskPrompt,
						FrozenBase:   frozenSHA,
						AuthorFamily: localProf.Family,
						JudgeProfile: paidProf,
						Groups:       repGroups,
						Timeout:      spec.AgentTimeout,
					})
					report.PaidCalls++
					if err != nil {
						report.Error = err.Error()
						report.WallSeconds = time.Since(t0).Seconds()
						_ = saveArtifacts(report)
						return report, err
					}
				}
			}
		}
	}

	report.Judge = verdict

	// 7. Сборка результирующей ветки fibe/<task-id>, если выбран победитель.
	if verdict != nil && verdict.Verdict == "winner" && verdict.WinnerIndex > 0 {
		winner, ok := findCandidateByIndex(candidates, report.Repair, verdict.WinnerIndex)
		if !ok {
			report.Error = fmt.Sprintf("кандидат-победитель #%d не найден", verdict.WinnerIndex)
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

			branch, commits, bErr := repo.CreateResultBranch(ctx, gitx.ResultBranchOptions{
				TaskID:      spec.TaskID,
				BaseCommit:  baseSHA,
				FrozenBase:  frozenSHA,
				WinnerPatch: winner.Patch,
				ProbeFiles:  probeFiles,
			})
			if bErr != nil {
				report.Error = bErr.Error()
				report.WallSeconds = time.Since(t0).Seconds()
				_ = saveArtifacts(report)
				return report, bErr
			}
			report.Branch = branch
			report.BranchCommits = commits
			report.WinnerIndex = winner.Index
			if verdict.Unjudged {
				report.Status = StatusReadyForReviewUnjudged
			} else {
				report.Status = StatusReadyForReview
			}
		}
	}

	report.WallSeconds = time.Since(t0).Seconds()
	if err := saveArtifacts(report); err != nil {
		return report, fmt.Errorf("сохранение артефактов прогона: %w", err)
	}
	return report, nil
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

// Doctor проверяет наличие git/go/claude, доступность стенда /v1/models и запускаемость гейта.
func (e *Engine) Doctor(ctx context.Context, repoRoot string, cfg *config.Config, gateCmd string) *DoctorReport {
	rep := &DoctorReport{OK: true}
	add := func(name string, ok bool, details string) {
		rep.Checks = append(rep.Checks, DoctorCheck{Name: name, OK: ok, Details: details})
		if !ok {
			rep.OK = false
		}
	}

	for _, bin := range []string{"git", "go", "claude"} {
		path, err := exec.LookPath(bin)
		if err != nil {
			add("cli:"+bin, false, "не найден в PATH")
		} else {
			add("cli:"+bin, true, path)
		}
	}

	if cfg != nil && cfg.DefaultLocal != "" {
		if prof, ok := cfg.Profiles[cfg.DefaultLocal]; ok && prof.Kind == config.KindLocalStand {
			pRes, err := e.prober.Probe(ctx, prof)
			if err != nil {
				add("stand", false, err.Error())
			} else {
				rep.Stand = pRes
				detail := fmt.Sprintf("model=%s family=%s optimal_jobs=%d", pRes.ModelID, pRes.Family, pRes.OptimalJobs)
				if pRes.Warning != "" {
					detail += " (" + pRes.Warning + ")"
				}
				add("stand", true, detail)
			}
		}
	}

	if gateCmd == "" && cfg != nil {
		gateCmd = cfg.GateCmd
	}
	if gateCmd != "" && repoRoot != "" {
		gRes, err := gate.Run(ctx, repoRoot, gateCmd, 2*time.Minute)
		if err != nil {
			add("gate", false, err.Error())
		} else {
			add("gate", true, fmt.Sprintf("запускается (passed=%v exit=%d dur=%s)", gRes.Passed, gRes.ExitCode, gRes.Duration.Round(time.Millisecond)))
		}
	}
	return rep
}

func resolveProfiles(cfg *config.Config, slider Slider) (localProf, paidProf config.Profile, err error) {
	if cfg == nil || len(cfg.Profiles) == 0 {
		return config.Profile{}, config.Profile{}, errors.New("не найдены профили в ~/.config/fibe/profiles.yaml или .fibe/profiles.yaml")
	}
	localName := cfg.DefaultLocal
	if localName == "" {
		for name, p := range cfg.Profiles {
			if p.Lane == config.LaneFree {
				localName = name
				break
			}
		}
	}
	var ok bool
	localProf, ok = cfg.Profiles[localName]
	if !ok {
		return config.Profile{}, config.Profile{}, fmt.Errorf("локальный профиль %q не найден в конфиге", localName)
	}

	if slider == SliderCheap {
		return localProf, config.Profile{}, nil
	}
	paidName := cfg.DefaultPaid
	if paidName == "" {
		for name, p := range cfg.Profiles {
			if p.Lane == config.LanePaid {
				paidName = name
				break
			}
		}
	}
	paidProf, ok = cfg.Profiles[paidName]
	if !ok {
		return config.Profile{}, config.Profile{}, fmt.Errorf("платный профиль %q для судьи не найден в конфиге", paidName)
	}
	return localProf, paidProf, nil
}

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
			feedback = "Вывод падения гейта:\n" + c.GateOutput
			return seedPatch, feedback
		}
	}
	return "", "Все предыдущие попытки не прошли гейт."
}

func findCandidateByIndex(candidates []swarm.CandidateResult, repair *swarm.CandidateResult, idx int) (swarm.CandidateResult, bool) {
	if repair != nil && repair.Index == idx {
		return *repair, true
	}
	for _, c := range candidates {
		if c.Index == idx {
			return c, true
		}
	}
	return swarm.CandidateResult{}, false
}

func saveArtifacts(rep *RunReport) error {
	if rep.RunDir == "" {
		return nil
	}
	if err := os.MkdirAll(rep.RunDir, 0o755); err != nil {
		return err
	}
	for _, c := range rep.Candidates {
		prefix := fmt.Sprintf("c%d", c.Index)
		if err := os.WriteFile(filepath.Join(rep.RunDir, prefix+".patch"), []byte(c.Patch), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(rep.RunDir, prefix+".gate.log"), []byte(c.GateOutput), 0o644); err != nil {
			return err
		}
		if len(c.RawOutput) > 0 {
			_ = os.WriteFile(filepath.Join(rep.RunDir, prefix+".raw.json"), c.RawOutput, 0o644)
		}
	}
	if rep.Repair != nil {
		_ = os.WriteFile(filepath.Join(rep.RunDir, "repair1.patch"), []byte(rep.Repair.Patch), 0o644)
		_ = os.WriteFile(filepath.Join(rep.RunDir, "repair1.gate.log"), []byte(rep.Repair.GateOutput), 0o644)
	}
	if rep.Judge != nil {
		jBytes, err := json.MarshalIndent(rep.Judge, "", "  ")
		if err == nil {
			_ = os.WriteFile(filepath.Join(rep.RunDir, "judge.json"), jBytes, 0o644)
		}
	}
	rBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(rep.RunDir, "report.json"), rBytes, 0o644)
}
