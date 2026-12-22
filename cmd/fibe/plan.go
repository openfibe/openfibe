// Package main — подкоманды fibe plan и fibe do: платный планировщик
// и автономный вход «план + прогон» (design add-plan-and-do §5).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/planner"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/store"
)

// cmdPlan реализует fibe plan [флаги] "<текст задачи>": строит и проверяет план
// платным планировщиком, сохраняет его в .fibe/plans/<id>.json и печатает сводку.
// Коды выхода: 0 — план сохранён; 2 — ошибки использования; 130 — сигнал;
// 1 — остальные ошибки, включая сбой записи файла (план при этом печатается).
func cmdPlan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		taskID     = fs.String("id", "", "task identifier (default t-<timestamp>)")
		repoDir    = fs.String("repo", ".", "git repository root")
		baseRef    = fs.String("base", "HEAD", "base git ref")
		specPath   = fs.String("spec", "", "path to the file with the task text")
		cheap      = fs.Bool("cheap", false, "--cheap mode (one planner attempt)")
		balanced   = fs.Bool("balanced", false, "--balanced mode (default)")
		quality    = fs.Bool("quality", false, "--quality mode")
		timeoutMin = fs.Int("timeout", 20, "timeout of the planner call in minutes")
		jsonOut    = fs.Bool("json", false, "print the saved plan as JSON")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	request, code := planTaskText(fs, *specPath, stderr, "fibe plan")
	if code != 0 {
		return code
	}
	absRepo, err := filepath.Abs(*repoDir)
	if err != nil {
		fmt.Fprintf(stderr, "fibe plan: %v\n", err)
		return 1
	}
	globalDir, _ := config.GlobalDir()
	cfg, err := config.Load(globalDir, absRepo)
	if err != nil {
		fmt.Fprintf(stderr, "fibe plan: load config: %v\n", err)
		return 1
	}
	// Контекст с сигналами — тот же, что у fibe run.
	ctx, stop := signalContext(context.Background(), onSignalNotice)
	defer stop()
	history := planHistory(ctx, absRepo, cfg, stderr)

	eng := run.NewEngine(nil, nil).WithJournal(openJournal())
	saved, err := eng.PlanTask(ctx, run.PlanSpec{
		TaskID:       *taskID,
		RepoRoot:     absRepo,
		Request:      request,
		BaseRef:      *baseRef,
		Slider:       planSlider(*cheap, *balanced, *quality),
		AgentTimeout: time.Duration(*timeoutMin) * time.Minute,
		Config:       cfg,
		History:      history,
		OnEvent:      printEventProgress(),
	})
	if saved != nil {
		writePlan(stdout, saved, *jsonOut)
	}
	if err != nil {
		fmt.Fprintf(stderr, "fibe plan: %v\n", err)
		if ctx.Err() != nil {
			return 130
		}
		return 1
	}
	return 0
}

// cmdDo реализует fibe do [флаги] ("<текст задачи>" | --plan <файл>): план плюс
// прогон роя тем же движком, что fibe run. До старта прогона ошибки — код 1
// (при сигнале — 130); после — коды и вывод, как у cmdRun.
func cmdDo(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("do", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		taskID         = fs.String("id", "", "task identifier (default t-<timestamp>)")
		repoDir        = fs.String("repo", ".", "git repository root")
		baseRef        = fs.String("base", "HEAD", "base git ref")
		specPath       = fs.String("spec", "", "path to the file with the task text")
		planPath       = fs.String("plan", "", "saved plan file (executed without the planner)")
		cheap          = fs.Bool("cheap", false, "--cheap mode")
		balanced       = fs.Bool("balanced", false, "--balanced mode (default)")
		quality        = fs.Bool("quality", false, "--quality mode")
		gateTimeoutMin = fs.Int("gate-timeout", 0, "gate timeout in minutes (0 — gate_timeout_min from the config, otherwise 5)")
		timeoutMin     = fs.Int("timeout", 20, "timeout of one call in minutes")
		forceProbes    = fs.Bool("probes", false, "force blind probes on")
		noKeepProbe    = fs.Bool("no-keep-probes", false, "do not keep passed probes as a second commit")
		sandboxFlag    = fs.Bool("sandbox", false, "run candidate code in a disposable container without network (sandbox from the shared config)")
		jsonOut        = fs.Bool("json", false, "print the report as JSON")
		skillNames     multiFlag
	)
	fs.Var(&skillNames, "skill", "name of a skill to inject into the task text (repeatable or comma-separated)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *gateTimeoutMin < 0 {
		fmt.Fprintf(stderr, "fibe do: --gate-timeout must not be negative: %d\n", *gateTimeoutMin)
		return 2
	}
	planFile := strings.TrimSpace(*planPath)
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if planFile != "" && (text != "" || strings.TrimSpace(*specPath) != "") {
		fmt.Fprintln(stderr, "fibe do: --plan cannot be combined with the task text or --spec")
		return 2
	}
	request := ""
	if planFile == "" {
		var code int
		request, code = planTaskText(fs, *specPath, stderr, "fibe do")
		if code != 0 {
			return code
		}
	}

	// Ползунок при --plan: флаг важнее файла, файл важнее balanced (решение 8).
	sliderExplicit := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "cheap", "balanced", "quality":
			sliderExplicit = true
		}
	})
	slider := planSlider(*cheap, *balanced, *quality)
	var savedPlan *planner.Saved
	if planFile != "" {
		data, rErr := os.ReadFile(planFile)
		if rErr != nil {
			fmt.Fprintf(stderr, "fibe do: read --plan %s: %v\n", planFile, rErr)
			return 1
		}
		var sp planner.Saved
		if uErr := json.Unmarshal(data, &sp); uErr != nil {
			fmt.Fprintf(stderr, "fibe do: parse --plan %s: %v\n", planFile, uErr)
			return 1
		}
		savedPlan = &sp
		if !sliderExplicit {
			if sp.Slider != "" {
				slider = run.Slider(sp.Slider)
			} else {
				slider = run.SliderBalanced
			}
		}
	}

	absRepo, err := filepath.Abs(*repoDir)
	if err != nil {
		fmt.Fprintf(stderr, "fibe do: %v\n", err)
		return 1
	}
	globalDir, _ := config.GlobalDir()
	cfg, err := config.Load(globalDir, absRepo)
	if err != nil {
		fmt.Fprintf(stderr, "fibe do: load config: %v\n", err)
		return 1
	}
	// Песочница собирается до любых действий прогона: отказ не создаёт .fibe
	// и не вызывает планировщик.
	ctx, stop := signalContext(context.Background(), onSignalNotice)
	defer stop()
	var sbx sandbox.Env
	if *sandboxFlag {
		ok := false
		sbx, ok = sandboxEnvFor(ctx, "do", cfg, stderr)
		if !ok {
			if ctx.Err() != nil {
				return 130
			}
			return 1
		}
	}

	history := planHistory(ctx, absRepo, cfg, stderr)

	var keepProbes *bool
	if *noKeepProbe {
		f := false
		keepProbes = &f
	}
	eng := newEngine()
	rep, err := eng.DoTask(ctx, run.DoSpec{
		PlanSpec: run.PlanSpec{
			TaskID:       *taskID,
			RepoRoot:     absRepo,
			Request:      request,
			BaseRef:      *baseRef,
			Slider:       slider,
			AgentTimeout: time.Duration(*timeoutMin) * time.Minute,
			Config:       cfg,
			History:      history,
			OnEvent:      printEventProgress(),
		},
		Plan:        savedPlan,
		GateTimeout: time.Duration(*gateTimeoutMin) * time.Minute,
		ForceProbes: *forceProbes,
		KeepProbes:  keepProbes,
		Sandbox:     sbx,
		Skills:      skillNames,
		SkillRoots:  skillRoots(absRepo),
	})

	if rep != nil {
		fmt.Fprintf(stderr, "Plan: class=%s workflow=%s gate: %s (paid calls for the plan: %d)\n",
			rep.TaskClass, planner.WorkflowBestOfN, rep.GateCmd, rep.PlanPaidCalls)
		if *jsonOut {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
		} else {
			printDoSummary(stdout, rep)
		}
		if note := journalNote(rep); note != "" {
			fmt.Fprintln(stderr, note)
		}
		writeSelectHint(stderr, rep, err)
	}
	interrupted := ctx.Err() != nil
	if err != nil {
		fmt.Fprintf(stderr, "fibe do: %v\n", err)
		return runExitCode(rep, err, interrupted)
	}
	return runExitCode(rep, nil, interrupted)
}

// planTaskText собирает текст задачи из аргументов и --spec (как fibe run:
// аргумент и спецификация склеиваются через пустую строку). Пустой текст —
// ошибка использования, код 2.
func planTaskText(fs *flag.FlagSet, specPath string, stderr io.Writer, prefix string) (string, int) {
	request := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if strings.TrimSpace(specPath) != "" {
		data, err := os.ReadFile(specPath)
		if err != nil {
			fmt.Fprintf(stderr, "%s: read --spec %s: %v\n", prefix, specPath, err)
			return "", 1
		}
		if request != "" {
			request += "\n\n"
		}
		request += strings.TrimSpace(string(data))
	}
	if strings.TrimSpace(request) == "" {
		fmt.Fprintf(stderr, "%s: task text is required (as an argument or with --spec)\n", prefix)
		return "", 2
	}
	return request, 0
}

// planSlider выбирает ползунок по флагам --cheap/--balanced/--quality.
func planSlider(cheap, balanced, quality bool) run.Slider {
	switch {
	case cheap:
		return run.SliderCheap
	case quality:
		return run.SliderQuality
	default:
		return run.SliderBalanced
	}
}

// planHistory читает ячейки журнала репозитория для промпта планировщика;
// сбой журнала — предупреждение в stderr и пустая история.
func planHistory(ctx context.Context, repoDir string, cfg *config.Config, stderr io.Writer) []store.Cell {
	key, err := store.RepoKey(repoDir)
	if err != nil {
		fmt.Fprintf(stderr, "Warning: journal was not read: %v\n", err)
		return nil
	}
	cells, err := openJournal().Stats(ctx, key, store.ResolveMinN(cfg.JournalMinN))
	if err != nil {
		fmt.Fprintf(stderr, "Warning: journal was not read: %v\n", err)
		return nil
	}
	return cells
}

// writePlan печатает план в stdout: с --json — только сохранённый план в JSON,
// иначе — текстовая сводка planSummary.
func writePlan(w io.Writer, s *planner.Saved, jsonOut bool) {
	if jsonOut {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(s)
		return
	}
	fmt.Fprintln(w, planSummary(s))
}

// planSummary — текстовая сводка плана для stdout.
func planSummary(s *planner.Saved) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan %s: %s / %s (%s)\n", s.TaskID, s.Plan.Class, s.Plan.Workflow, s.Plan.GateMode)
	fmt.Fprintf(&b, "Gate: %s\n", s.Plan.GateCommand())
	fmt.Fprintf(&b, "Task: %s\n", s.Plan.Task)
	if strings.TrimSpace(s.Plan.Rationale) != "" {
		fmt.Fprintf(&b, "Rationale: %s\n", s.Plan.Rationale)
	}
	fmt.Fprintf(&b, "Slider: %s; paid calls for the plan: %d\n", s.Slider, s.PaidCalls)
	return b.String()
}

// printDoSummary печатает сводку прогона fibe do: полная сводка fibe run
// (кандидаты, test_author, судья, зонды — design §5) и строка платных вызовов с планом.
func printDoSummary(w io.Writer, rep *run.RunReport) {
	printRunSummary(rep)
	fmt.Fprintf(w, "Total paid calls with the plan: %d (for the plan: %d, run ceiling: %d)\n",
		rep.PaidCalls+rep.PlanPaidCalls, rep.PlanPaidCalls, rep.MaxPaidCalls)
}
