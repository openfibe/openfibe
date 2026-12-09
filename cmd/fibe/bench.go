package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/bench"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// benchDeps — зависимости команды fibe bench (ручной DI без пакетных переменных).
// Runner не nil — им прогоняются задачи (так делают тесты); иначе движок
// создаётся run.NewEngine(deps.Exec, deps.Prober) без WithJournal: журнал не пишется.
type benchDeps struct {
	Runner bench.TaskRunner
	Exec   executor.Executor
	Prober run.StandProber
	Config *config.Config
}

// cmdBench выполняет fibe bench и подкоманду fibe bench compare.
// Коды выхода: 0 — прошёл (с эталоном — без просадки), 4 — просадка,
// 1 — сбой бенча, 2 — ошибка использования, 130 — прерывание.
func cmdBench(args []string, stdout, stderr io.Writer, deps benchDeps) int {
	if len(args) > 0 && args[0] == "compare" {
		return benchCompare(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		tasksPath      = fs.String("tasks", "", "файл набора задач JSONL (обязателен)")
		repoPath       = fs.String("repo", "", "исходный git-репозиторий (обязателен)")
		executorFlag   = fs.String("executor", "", "исполнитель локальной полосы: cli | native (по умолчанию — профиль)")
		outDir         = fs.String("out", "", "каталог бенча (по умолчанию .fibe/bench/<исполнитель>-<timestamp>)")
		only           = fs.String("only", "", "id задач через запятую")
		n              = fs.Int("n", 0, "число кандидатов (0 — по ползунку)")
		timeoutMin     = fs.Int("timeout", 20, "таймаут одного кандидата в минутах")
		gateTimeoutMin = fs.Int("gate-timeout", 0, "срок гейта в минутах (0 — значение по умолчанию)")
		baselinePath   = fs.String("baseline", "", "эталон bench.json для сравнения")
		sandboxFlag    = fs.Bool("sandbox", false, "исполнять код кандидата в одноразовом контейнере без сети (sandbox из общего конфига)")
		cheap          = fs.Bool("cheap", false, "ползунок cheap")
		balanced       = fs.Bool("balanced", false, "ползунок balanced (по умолчанию)")
		quality        = fs.Bool("quality", false, "ползунок quality")
		jsonOut        = fs.Bool("json", false, "вывести bench.json в stdout")
	)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	// Лишний позиционный аргумент останавливает разбор флагов: всё после него
	// (например, --cheap) молча потерялось бы, поэтому это ошибка использования.
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "fibe bench: лишние аргументы: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	if *tasksPath == "" || *repoPath == "" {
		fmt.Fprintln(stderr, "fibe bench: обязательны --tasks и --repo")
		return 2
	}
	if *executorFlag != "" && *executorFlag != config.ExecutorCLI && *executorFlag != config.ExecutorNative {
		fmt.Fprintf(stderr, "fibe bench: --executor должен быть cli или native: %q\n", *executorFlag)
		return 2
	}
	if *n < 0 {
		fmt.Fprintf(stderr, "fibe bench: --n должен быть неотрицательным: %d\n", *n)
		return 2
	}
	if *timeoutMin < 0 {
		fmt.Fprintf(stderr, "fibe bench: --timeout должен быть неотрицательным: %d\n", *timeoutMin)
		return 2
	}
	if *gateTimeoutMin < 0 {
		fmt.Fprintf(stderr, "fibe bench: --gate-timeout должен быть неотрицательным: %d\n", *gateTimeoutMin)
		return 2
	}

	slider := run.SliderBalanced
	choices := 0
	for _, on := range []bool{*cheap, *balanced, *quality} {
		if on {
			choices++
		}
	}
	if choices > 1 {
		fmt.Fprintln(stderr, "fibe bench: укажите ровно один ползунок: --cheap | --balanced | --quality")
		return 2
	}
	switch {
	case *cheap:
		slider = run.SliderCheap
	case *quality:
		slider = run.SliderQuality
	}

	// Набор задач и отбор --only проверяются до любых действий.
	tasks, err := loadTasksFile(*tasksPath)
	if err != nil {
		fmt.Fprintf(stderr, "fibe bench: %v\n", err)
		return 2
	}
	selected, err := selectTasks(tasks, *only)
	if err != nil {
		fmt.Fprintf(stderr, "fibe bench: %v\n", err)
		return 2
	}

	// Эталон читается и сверяется по ползунку до первой задачи.
	var baseline *bench.Result
	if *baselinePath != "" {
		baseline, err = bench.ReadResult(*baselinePath)
		if err != nil {
			fmt.Fprintf(stderr, "fibe bench: %v\n", err)
			return 1
		}
		if err := bench.CheckSlider(baseline, slider); err != nil {
			fmt.Fprintf(stderr, "fibe bench: %v\n", err)
			return 1
		}
	}

	out := *outDir
	if out == "" {
		label := *executorFlag
		if label == "" {
			label = "profile"
		}
		out = filepath.Join(".fibe", "bench", label+"-"+time.Now().Format("20060102-150405"))
	}
	// Каталог бенча должен быть новым или пустым: отказ как ошибка использования,
	// до вызова движка.
	if entries, err := os.ReadDir(out); err == nil && len(entries) > 0 {
		fmt.Fprintf(stderr, "fibe bench: каталог %s не пуст\n", out)
		return 2
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(stderr, "fibe bench: проверка каталога %s: %v\n", out, err)
		return 2
	}

	cfg := deps.Config
	if cfg == nil {
		// Конфиг — глобальный слой и .fibe/profiles.yaml текущего каталога, не --repo.
		globalDir, _ := config.GlobalDir()
		loaded, err := config.Load(globalDir, ".")
		if err != nil {
			fmt.Fprintf(stderr, "fibe bench: загрузка конфига: %v\n", err)
			return 1
		}
		cfg = loaded
	}

	runner := deps.Runner
	if runner == nil {
		// Движок без WithJournal: прогоны бенча не пишут журнал.
		runner = run.NewEngine(deps.Exec, deps.Prober)
	}

	// Песочница собирается до прогона задач: отказ завершает бенч с кодом 1.
	var sbx sandbox.Env
	if *sandboxFlag {
		ok := false
		sbx, ok = sandboxEnvFor("bench", cfg, stderr)
		if !ok {
			return 1
		}
	}

	ctx, stop := signalContext(context.Background(), onSignalNotice)
	defer stop()

	opts := bench.Options{
		TasksPath:    *tasksPath,
		SrcRepo:      *repoPath,
		OutDir:       out,
		Executor:     *executorFlag,
		Slider:       slider,
		N:            *n,
		AgentTimeout: time.Duration(*timeoutMin) * time.Minute,
		GateTimeout:  time.Duration(*gateTimeoutMin) * time.Minute,
		Config:       cfg,
		Sandbox:      sbx,
		OnTaskDone: func(i, total int, tr bench.TaskResult) {
			fmt.Fprintf(stderr, "[%d/%d] %s %s green %d/%d judge=%s %.0fs",
				i, total, tr.ID, tr.Status, tr.Green, tr.Candidates, dashIfEmpty(tr.JudgeVerdict), tr.WallSec)
			if tr.Error != "" {
				fmt.Fprintf(stderr, " ошибка: %s", strings.ReplaceAll(tr.Error, "\n", " "))
			}
			fmt.Fprintln(stderr)
		},
	}
	res, err := bench.Run(ctx, runner, selected, opts)
	if err != nil {
		fmt.Fprintf(stderr, "fibe bench: %v\n", err)
		return 1
	}
	if res.Interrupted {
		fmt.Fprintln(stderr, "fibe bench: прогон прерван")
		return 130
	}

	var comparison *bench.Comparison
	if baseline != nil {
		comparison, err = bench.Compare(baseline, res)
		if err != nil {
			fmt.Fprintf(stderr, "fibe bench: %v\n", err)
			return 1
		}
		res.Comparison = comparison
		if wErr := bench.WriteResult(filepath.Join(out, bench.ResultFile), res); wErr != nil {
			fmt.Fprintf(stderr, "fibe bench: %v\n", wErr)
			return 1
		}
	}

	if *jsonOut {
		data, mErr := json.MarshalIndent(res, "", "  ")
		if mErr != nil {
			fmt.Fprintf(stderr, "fibe bench: сборка JSON: %v\n", mErr)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
	} else {
		printBenchSummary(stdout, res.Summary)
		if comparison != nil {
			printComparison(stdout, comparison)
		}
	}
	if comparison != nil && !comparison.OK {
		return 4
	}
	return 0
}

// benchCompare выполняет fibe bench compare <эталон> <текущий> [--json].
func benchCompare(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bench compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonOut := fs.Bool("json", false, "вывести сравнение в формате JSON")
	// Флаги разбираются и между файлами, и после них (как у fibe select):
	// flag.Parse останавливается на первом позиционном аргументе.
	var files []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if fs.NArg() == 0 {
			break
		}
		files = append(files, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if len(files) > 2 {
		fmt.Fprintf(stderr, "fibe bench compare: лишние аргументы: %s\n", strings.Join(files[2:], " "))
		return 2
	}
	if len(files) != 2 {
		fmt.Fprintln(stderr, "Использование: fibe bench compare <эталон.json> <текущий.json> [--json]")
		return 2
	}
	base, err := bench.ReadResult(files[0])
	if err != nil {
		fmt.Fprintf(stderr, "fibe bench compare: %v\n", err)
		return 1
	}
	cur, err := bench.ReadResult(files[1])
	if err != nil {
		fmt.Fprintf(stderr, "fibe bench compare: %v\n", err)
		return 1
	}
	comparison, err := bench.Compare(base, cur)
	if err != nil {
		fmt.Fprintf(stderr, "fibe bench compare: %v\n", err)
		return 1
	}
	if *jsonOut {
		data, mErr := json.MarshalIndent(comparison, "", "  ")
		if mErr != nil {
			fmt.Fprintf(stderr, "fibe bench compare: сборка JSON: %v\n", mErr)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
	} else {
		printComparison(stdout, comparison)
	}
	if !comparison.OK {
		return 4
	}
	return 0
}

// loadTasksFile читает набор задач из JSONL-файла.
func loadTasksFile(path string) ([]bench.Task, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("чтение набора задач %s: %w", path, err)
	}
	defer f.Close()
	tasks, err := bench.LoadTasks(f)
	if err != nil {
		return nil, fmt.Errorf("набор задач %s: %w", path, err)
	}
	if len(tasks) == 0 {
		return nil, fmt.Errorf("набор задач %s пуст", path)
	}
	return tasks, nil
}

// selectTasks отбирает задачи по --only (id через запятую); неизвестный id — ошибка.
func selectTasks(tasks []bench.Task, only string) ([]bench.Task, error) {
	only = strings.TrimSpace(only)
	if only == "" {
		return tasks, nil
	}
	byID := make(map[string]bench.Task, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	var want []string
	for _, part := range strings.Split(only, ",") {
		if p := strings.TrimSpace(part); p != "" {
			want = append(want, p)
		}
	}
	var selected []bench.Task
	for _, id := range want {
		t, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("задача %q отсутствует в наборе", id)
		}
		selected = append(selected, t)
	}
	if len(selected) == 0 {
		return nil, errors.New("--only пуст")
	}
	return selected, nil
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// printBenchSummary печатает сводку бенча простым текстом (без ANSI).
func printBenchSummary(w io.Writer, s bench.Summary) {
	fmt.Fprintf(w, "задачи: %d, ошибок: %d\n", s.Tasks, s.Errors)
	fmt.Fprintf(w, "кандидаты: %d, зелёных: %d, dq: %d, таймаутов: %d\n", s.Candidates, s.Green, s.DQ, s.TimedOut)
	fmt.Fprintf(w, "pass@1: %s, pass@N: %s\n", fmtOpt(s.PassAt1), fmtOpt(s.PassAtN))
	fmt.Fprintf(w, "судья: %d/%d принят (%s)\n", s.JudgeAccepted, s.Judged, fmtOpt(s.JudgeAcceptRate))
	fmt.Fprintf(w, "зонды: %d/%d (%s)\n", s.ProbesPassed, s.ProbesTotal, fmtOpt(s.ProbeCompleteness))
	fmt.Fprintf(w, "медиана задачи: %s, медиана кандидата: %s, платных вызовов: %d\n",
		fmtSec(s.MedianTaskSec), fmtSec(s.MedianCandidateSec), s.PaidCalls)
}

// printComparison печатает таблицу проверок сравнения и итог.
func printComparison(w io.Writer, c *bench.Comparison) {
	fmt.Fprintf(w, "общих задач: %d, только эталон: %d, только текущий: %d\n",
		len(c.Common), len(c.OnlyBaseline), len(c.OnlyCurrent))
	fmt.Fprintf(w, "%-22s %-11s %-10s %-10s %s\n", "метрика", "статус", "эталон", "текущий", "правило")
	for _, ch := range c.Checks {
		fmt.Fprintf(w, "%-22s %-11s %-10s %-10s %s\n", ch.Metric, string(ch.Status), fmtOpt(ch.Baseline), fmtOpt(ch.Current), ch.Rule)
	}
	if c.OK {
		fmt.Fprintln(w, "итог: без просадки")
	} else {
		fmt.Fprintln(w, "итог: просадка")
	}
}

func fmtOpt(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.3f", *v)
}

func fmtSec(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.1fс", *v)
}
