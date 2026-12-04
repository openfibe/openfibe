// Команда fibe — тонкий CLI поверх internal/core.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/run"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "run":
		os.Exit(cmdRun(os.Args[2:]))
	case "doctor":
		os.Exit(cmdDoctor(os.Args[2:]))
	case "-h", "--help", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "fibe: неизвестная подкоманда %q\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `Использование:
  fibe run    [флаги]  — прямой запуск роя без LLM-планера
  fibe doctor [флаги]  — проверка стенда (/v1/models), CLI и гейта`)
}

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if p := strings.TrimSpace(part); p != "" {
			*m = append(*m, p)
		}
	}
	return nil
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var (
		taskID      = fs.String("id", "", "идентификатор задачи (по умолчанию t-<timestamp>)")
		repoDir     = fs.String("repo", ".", "корень git-репозитория")
		specPath    = fs.String("spec", "", "путь к файлу спецификации задачи")
		promptText  = fs.String("prompt", "", "текст задачи напрямую")
		baseRef     = fs.String("base", "HEAD", "базовая git-ссылка")
		pkgs        = fs.String("pkgs", "", "пакеты Go для дефолтного гейта (например, ./internal/core/gate)")
		gateCmd     = fs.String("gate", "", "явная команда гейта")
		gateMode    = fs.String("gate-mode", string(gate.ModeRedGreen), "режим гейта: red_green | regression")
		n           = fs.Int("n", 0, "число локальных кандидатов (0 = по ползунку)")
		cheap       = fs.Bool("cheap", false, "режим --cheap (без судьи)")
		balanced    = fs.Bool("balanced", false, "режим --balanced (по умолчанию)")
		quality     = fs.Bool("quality", false, "режим --quality (+1 Sonnet кандидат, всегда зонды)")
		forceProbes = fs.Bool("probes", false, "принудительно включить слепые зонды")
		noKeepProbe = fs.Bool("no-keep-probes", false, "не сохранять прошедшие зонды вторым коммитом")
		isolated    = fs.Bool("isolated-snapshot", false, "изолированный однокоммитный снимок (для бенчмарка)")
		timeoutMin  = fs.Int("timeout", 20, "таймаут одного кандидата в минутах")
		jsonOut     = fs.Bool("json", false, "вывести отчёт в формате JSON")
		frozen      multiFlag
	)
	fs.Var(&frozen, "frozen-tests", "замороженные тестовые файлы (можно повторять или через запятую)")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	absRepo, err := filepath.Abs(*repoDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fibe run: %v\n", err)
		return 1
	}

	prompt := strings.TrimSpace(*promptText)
	if *specPath != "" {
		data, rErr := os.ReadFile(*specPath)
		if rErr != nil {
			fmt.Fprintf(os.Stderr, "fibe run: чтение --spec %s: %v\n", *specPath, rErr)
			return 1
		}
		if prompt != "" {
			prompt += "\n\n"
		}
		prompt += string(data)
	}

	slider := run.SliderBalanced
	switch {
	case *cheap:
		slider = run.SliderCheap
	case *quality:
		slider = run.SliderQuality
	case *balanced:
		slider = run.SliderBalanced
	}

	gCmd := strings.TrimSpace(*gateCmd)
	if gCmd == "" && strings.TrimSpace(*pkgs) != "" {
		gCmd = fmt.Sprintf("go build ./... && go vet %s && go test -count=1 %s", *pkgs, *pkgs)
	}

	globalDir, _ := config.GlobalDir()
	cfg, err := config.Load(globalDir, absRepo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fibe run: загрузка конфига: %v\n", err)
		return 1
	}

	var keepProbes *bool
	if *noKeepProbe {
		f := false
		keepProbes = &f
	}

	eng := run.NewEngine(nil, nil)
	rep, err := eng.RunTask(context.Background(), run.RunSpec{
		TaskID:           *taskID,
		RepoRoot:         absRepo,
		TaskPrompt:       prompt,
		BaseRef:          *baseRef,
		GateCmd:          gCmd,
		GateMode:         gate.Mode(*gateMode),
		FrozenTests:      frozen,
		Slider:           slider,
		N:                *n,
		ForceProbes:      *forceProbes,
		KeepProbes:       keepProbes,
		IsolatedSnapshot: *isolated,
		AgentTimeout:     time.Duration(*timeoutMin) * time.Minute,
		Config:           cfg,
	})

	if rep != nil {
		if *jsonOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
		} else {
			printRunSummary(rep)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "fibe run: %v\n", err)
		return 1
	}
	if rep.Status == run.StatusNeedsHuman {
		return 1
	}
	return 0
}

func printRunSummary(rep *run.RunReport) {
	fmt.Printf("Задача: %s | Статус: %s | Ползунок: %s | Время: %.1f с\n", rep.TaskID, rep.Status, rep.Slider, rep.WallSeconds)
	if rep.Stand != nil {
		fmt.Printf("Стенд: %s (family=%s, optimal_jobs=%d)\n", rep.Stand.ModelID, rep.Stand.Family, rep.Stand.OptimalJobs)
		if rep.Stand.Warning != "" {
			fmt.Printf("Предупреждение: %s\n", rep.Stand.Warning)
		}
	}
	for _, c := range rep.Candidates {
		fmt.Printf("  c%d [%s/%s]: gate=%v dq=%q lines=%d turns=%d dur=%s\n",
			c.Index, c.Lens, c.Model, c.GatePassed, c.DQ, c.DiffLines, c.Turns, c.Duration.Round(time.Second))
	}
	if rep.Repair != nil {
		fmt.Printf("  repair1: gate=%v dq=%q lines=%d\n", rep.Repair.GatePassed, rep.Repair.DQ, rep.Repair.DiffLines)
	}
	if rep.Escalated {
		if rep.Escalation != nil {
			fmt.Printf("  escalate(1) [%s]: gate=%v dq=%q lines=%d\n", rep.Escalation.Model, rep.Escalation.GatePassed, rep.Escalation.DQ, rep.Escalation.DiffLines)
		} else {
			fmt.Printf("  escalate(1): не выполнена (исчерпан бюджет платных вызовов)\n")
		}
	}
	if rep.Judge != nil {
		fmt.Printf("Судья: verdict=%s winner=#%d (%s)\n", rep.Judge.Verdict, rep.Judge.WinnerIndex, rep.Judge.Summary)
	}
	if rep.AuthorFamily != "" {
		fmt.Printf("Автор победителя: family=%s\n", rep.AuthorFamily)
	}
	if rep.AdvisoryCritic != "" {
		fmt.Printf("Критик-консультант (advisory, без veto): %s\n", rep.AdvisoryCritic)
	}
	if rep.Branch != "" {
		fmt.Printf("Ветка: %s (коммитов: %d) | Платных вызовов: %d | Артефакты: %s\n", rep.Branch, rep.BranchCommits, rep.PaidCalls, rep.RunDir)
	}
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	repoDir := fs.String("repo", ".", "корень репозитория")
	gateCmd := fs.String("gate", "", "команда гейта для проверки")
	jsonOut := fs.Bool("json", false, "вывести в JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	absRepo, err := filepath.Abs(*repoDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fibe doctor: %v\n", err)
		return 1
	}
	globalDir, _ := config.GlobalDir()
	cfg, err := config.Load(globalDir, absRepo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fibe doctor: загрузка конфига: %v\n", err)
		return 1
	}
	eng := run.NewEngine(nil, nil)
	rep := eng.Doctor(context.Background(), absRepo, cfg, *gateCmd)
	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
	} else {
		for _, c := range rep.Checks {
			mark := "OK"
			if !c.OK {
				mark = "FAIL"
			}
			fmt.Printf("[%s] %-12s %s\n", mark, c.Name, c.Details)
		}
	}
	if !rep.OK {
		return 1
	}
	return 0
}
