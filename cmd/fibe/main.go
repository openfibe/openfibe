// Команда fibe — тонкий CLI поверх internal/core.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/store"
)

func main() {
	dropRepoGitEnv() // адрес репозитория из git-хука не должен дойти до гейта
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "run":
		os.Exit(cmdRun(os.Args[2:]))
	case "plan":
		os.Exit(cmdPlan(os.Args[2:], os.Stdout, os.Stderr))
	case "do":
		os.Exit(cmdDo(os.Args[2:], os.Stdout, os.Stderr))
	case "select":
		os.Exit(cmdSelect(os.Args[2:]))
	case "doctor":
		os.Exit(cmdDoctor(os.Args[2:]))
	case "report":
		os.Exit(cmdReport(os.Args[2:], os.Stdout, os.Stderr))
	case "bench":
		// Зависимости по умолчанию: движок без журнала, конфиг грузит cmdBench (design §9).
		os.Exit(cmdBench(os.Args[2:], os.Stdout, os.Stderr, benchDeps{}))
	case "skills":
		os.Exit(cmdSkills(os.Args[2:], os.Stdout, os.Stderr))
	case "version", "--version":
		os.Exit(cmdVersion(os.Args[2:], os.Stdout, os.Stderr))
	case "-h", "--help", "help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "fibe: unknown subcommand %q\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `Usage:
  fibe plan [flags] "<task>"    — build and validate a task plan (paid planner)
  fibe do   [flags] "<task>"    — plan + swarm run (or --plan <file>)
  fibe run    [flags]           — run the swarm directly, without the LLM planner
  fibe select [flags] <task-id> — repeat the judge selection on the artifacts in .fibe/runs/<task-id>/
  fibe doctor [flags]           — check the model server (/v1/models), the CLI and the gate
  fibe bench  [flags]           — benchmark a task set: fibe bench --tasks <jsonl> --repo <git> [--json];
                                  compare with a baseline: fibe bench compare <baseline> <current>
  fibe report [flags]           — run journal statistics by task class and model
  fibe skills  [flags]          — SKILL.md files found, triggers, allow_shell status
  fibe version                  — version, platform and Go version of this binary`)
}

// formatEvent рендерит одно событие прогресса в одну строку для stderr (локальное время ЧЧ:ММ:СС).
func formatEvent(ev run.Event) string {
	ts := ev.Time.Local().Format("15:04:05")
	switch ev.Kind {
	case run.EventStageStart:
		if ev.Stage == run.StageTestAuthor {
			role := "test_author"
			if ev.Fallback {
				role += " fallback"
			}
			if ev.Fix {
				role += " fix"
			}
			return fmt.Sprintf("[%s] step: %s (%s, paid=%t)", ts, role, ev.Model, ev.Paid)
		}
		return fmt.Sprintf("[%s] step: %s", ts, ev.Stage)
	case run.EventCandidateStart:
		return fmt.Sprintf("[%s] c%d [%s] start", ts, ev.Index, ev.Lens)
	case run.EventCandidateGate:
		state := "started"
		if ev.Waiting {
			state = "waiting"
		}
		return fmt.Sprintf("[%s] c%d [%s] check: %s", ts, ev.Index, ev.Lens, state)
	case run.EventCandidateDone:
		if ev.Candidate == nil {
			return fmt.Sprintf("[%s] c%d [%s] result: no data", ts, ev.Index, ev.Lens)
		}
		line := fmt.Sprintf("[%s] c%d [%s] ", ts, ev.Index, ev.Lens)
		if ev.Candidate.GatePassed {
			line += "gate=green"
		} else {
			line += "gate=red"
		}
		if ev.Candidate.DQ != "" {
			line += " dq=" + string(ev.Candidate.DQ)
		}
		line += " " + ev.Candidate.Duration.Round(time.Second).String()
		return line
	case run.EventAgentProgress, run.EventStageUsage, run.EventRunUsage:
		// Ход агента, токены шага и счёт вызовов — для приложения: в терминале
		// они утопили бы строки шагов (cli-run «Счёт вызовов не печатается»).
		return ""
	case run.EventReviewStart:
		return fmt.Sprintf("[%s] reviewer %d [%s] start", ts, ev.Index, ev.Reviewer)
	case run.EventReviewDone:
		if ev.Review == nil {
			return fmt.Sprintf("[%s] reviewer %d result: no data", ts, ev.Index)
		}
		line := fmt.Sprintf("[%s] reviewer %d [%s] %s", ts, ev.Index, ev.Review.Profile, ev.Review.State)
		if ev.Review.Verdict != "" {
			line += ": " + ev.Review.Verdict
		}
		return line
	case run.EventPaidCall:
		return fmt.Sprintf("[%s] paid calls: %d", ts, ev.PaidCalls)
	case run.EventTaskDone:
		line := fmt.Sprintf("[%s] task finished: %s", ts, ev.Status)
		if ev.Reason != "" {
			line += ": " + strings.ReplaceAll(strings.TrimSpace(ev.Reason), "\n", " ")
		}
		return line
	default:
		return fmt.Sprintf("[%s] %s", ts, ev.Kind)
	}
}

// exitCodeFor сопоставляет статус прогона коду выхода: 0 — успех, 1 — NEEDS_HUMAN/ошибка,
// 3 — JUDGE_UNAVAILABLE, 130 — INTERRUPTED.
func exitCodeFor(st run.Status) int {
	switch st {
	case run.StatusReadyForReview, run.StatusReadyForReviewUnjudged:
		return 0
	case run.StatusJudgeUnavailable:
		return 3
	case run.StatusInterrupted:
		return 130
	default:
		return 1
	}
}

// runExitCode возвращает код выхода команды: 130 при прерывании сигналом (признак
// «сигнал был» надёжнее цепочки ошибок: прерванный fibe select после ответа судьи
// завершается NEEDS_HUMAN с ошибкой, не несущей context.Canceled), иначе 1 при ошибке,
// иначе код по статусу отчёта.
func runExitCode(rep *run.RunReport, err error, interrupted bool) int {
	if interrupted {
		return 130
	}
	if err != nil {
		return 1
	}
	return exitCodeFor(rep.Status)
}

// interruptSignals возвращает перехватываемые сигналы: SIGINT, SIGTERM и SIGHUP,
// если hupIgnored == false. Условность SIGHUP нужна, потому что signal.Notify
// снимает игнорирование, и nohup fibe … не должен умирать при закрытии терминала.
func interruptSignals(hupIgnored bool) []os.Signal {
	sigs := []os.Signal{syscall.SIGINT, syscall.SIGTERM}
	if !hupIgnored {
		sigs = append(sigs, syscall.SIGHUP)
	}
	return sigs
}

// signalContext возвращает контекст, отменяемый первым из сигналов interruptSignals(...).
// onSignal (может быть nil) вызывается ровно один раз — на первом сигнале, до отмены.
// Сигналы перехватываются до вызова stop: повторные поглощаются и не убивают процесс.
// Без signal.NotifyContext: он не даёт напечатать строку в момент сигнала
// и не отличает «пришёл сигнал» от внешнего вызова stop.
func signalContext(parent context.Context, onSignal func(os.Signal)) (context.Context, context.CancelFunc) {
	ctx, stop := context.WithCancel(parent)
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, interruptSignals(signal.Ignored(syscall.SIGHUP))...)
	go func() {
		select {
		case sig := <-ch:
			if onSignal != nil {
				onSignal(sig)
			}
			stop()
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		// Перехват снимаем только на выходе из команды: до этого повторный сигнал поглощается.
		signal.Stop(ch)
		stop()
	}
}

// onSignalNotice печатает в stderr единственную строку о первом сигнале
// (stdout остаётся чистым для --json).
func onSignalNotice(os.Signal) {
	fmt.Fprintln(os.Stderr, "fibe: signal received, stopping child processes…")
}

// selectHint возвращает подсказку о повторном выборе для статуса JUDGE_UNAVAILABLE
// (для остальных статусов — пустая строка).
func selectHint(rep *run.RunReport) string {
	if rep == nil || rep.Status != run.StatusJudgeUnavailable {
		return ""
	}
	reason := rep.JudgeUnavailable
	if strings.TrimSpace(reason) == "" {
		reason = "judge returned a refusal"
	}
	return fmt.Sprintf("Judge unavailable: %s\nReselect from the saved patches: fibe select %s", reason, rep.TaskID)
}

// unsavedReportNote возвращает предупреждение для статуса JUDGE_UNAVAILABLE,
// когда ошибка включает сбой сохранения артефактов; иначе — пустую строку.
// Решение о повторном выборе остаётся за человеком (D-015).
func unsavedReportNote(rep *run.RunReport, err error) string {
	if rep == nil || rep.Status != run.StatusJudgeUnavailable || !errors.Is(err, run.ErrSaveArtifacts) {
		return ""
	}
	return fmt.Sprintf("Warning: run artifacts were not saved completely. Actual paid calls: %d of %d; check paid_calls in %s before reselecting",
		rep.PaidCalls, rep.MaxPaidCalls, filepath.Join(rep.RunDir, "report.json"))
}

// writeSelectHint печатает в w подсказку о повторном выборе (selectHint);
// при сбое сохранения артефактов — с предупреждением перед ней.
func writeSelectHint(w io.Writer, rep *run.RunReport, err error) {
	h := selectHint(rep)
	if h == "" {
		return
	}
	if note := unsavedReportNote(rep, err); note != "" {
		fmt.Fprintln(w, note)
	}
	fmt.Fprintln(w, h)
}

// printEventProgress печатает события прогресса в stderr (stdout остаётся чистым для --json).
func printEventProgress() func(run.Event) { return printEventProgressTo(os.Stderr) }

// printEventProgressTo печатает события в w; пустую строку не печатает.
func printEventProgressTo(w io.Writer) func(run.Event) {
	return func(ev run.Event) {
		if line := formatEvent(ev); line != "" {
			fmt.Fprintln(w, line)
		}
	}
}

// printCmdError печатает ошибку в w: если текст уже начинается с имени команды
// (fibe select, fibe run), печатается как есть; иначе добавляется префикс «cmd: ».
func printCmdError(w io.Writer, cmd string, err error) {
	msg := err.Error()
	if !strings.HasPrefix(msg, cmd) {
		msg = cmd + ": " + msg
	}
	fmt.Fprintln(w, msg)
}

// parseSelectArgs разбирает аргументы fibe select: идентификатор — позиционный
// аргумент или --id, флаги после идентификатора тоже разбираются.
// Пустой --id считается незаданным; непустой --id вместе с позиционным — позиционный лишний.
func parseSelectArgs(fs *flag.FlagSet, args []string) (string, error) {
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	idFlag := func() string { return strings.TrimSpace(fs.Lookup("id").Value.String()) }
	if fs.NArg() == 0 {
		return idFlag(), nil
	}
	id := strings.TrimSpace(fs.Arg(0))
	// Флаги после идентификатора разбираем вторым проходом.
	if err := fs.Parse(fs.Args()[1:]); err != nil {
		return "", err
	}
	if fs.NArg() > 0 {
		return "", fmt.Errorf("extra arguments: %s", strings.Join(fs.Args(), " "))
	}
	if idFlag() != "" {
		return "", fmt.Errorf("extra arguments: %s", id)
	}
	return id, nil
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

// sandboxEnvFor строит среду исполнения из раздела sandbox общего конфига
// для команд с флагом --sandbox (design add-sandbox §11) через sandbox.ForUser.
// Пустой sandbox.image и любая другая ошибка — сообщение в stderr и ok == false
// (вызывающий завершается кодом 1 до любых действий прогона).
func sandboxEnvFor(ctx context.Context, cmd string, cfg *config.Config, stderr io.Writer) (sandbox.Env, bool) {
	if cfg == nil || strings.TrimSpace(cfg.Sandbox.Image) == "" {
		fmt.Fprintf(stderr, "fibe %s: --sandbox: sandbox.image is not set in the shared config\n", cmd)
		return nil, false
	}
	env, err := sandbox.ForUserContext(ctx, cfg.Sandbox.Runtime, cfg.Sandbox.Image, "")
	if err != nil {
		fmt.Fprintf(stderr, "fibe %s: --sandbox: %v\n", cmd, err)
		return nil, false
	}
	return env, true
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var (
		taskID         = fs.String("id", "", "task identifier (default t-<timestamp>)")
		repoDir        = fs.String("repo", ".", "git repository root")
		specPath       = fs.String("spec", "", "path to the task specification file")
		promptText     = fs.String("prompt", "", "task text given directly")
		baseRef        = fs.String("base", "HEAD", "base git ref")
		pkgs           = fs.String("pkgs", "", "Go packages for the default gate (for example, ./internal/core/gate); relative to --project when it is set")
		project        = fs.String("project", "", "subproject directory of a monorepo (for example, services/api): the toolchain and the gate are taken from it")
		taskClass      = fs.String("class", "", "task class: bugfix | feature | refactor | test | config_docs | perf_sec")
		gateCmd        = fs.String("gate", "", "explicit gate command")
		gateMode       = fs.String("gate-mode", string(gate.ModeRedGreen), "gate mode: red_green | regression")
		gateTimeoutMin = fs.Int("gate-timeout", 0, "gate timeout in minutes (0 — gate_timeout_min from the config, otherwise 5)")
		sandboxFlag    = fs.Bool("sandbox", false, "run candidate code in a disposable container without network (sandbox from the shared config)")
		n              = fs.Int("n", 0, "number of local candidates (0 = by the slider)")
		cheap          = fs.Bool("cheap", false, "--cheap mode (no judge)")
		balanced       = fs.Bool("balanced", false, "--balanced mode (default)")
		quality        = fs.Bool("quality", false, "--quality mode (+1 Sonnet candidate, probes always on)")
		forceProbes    = fs.Bool("probes", false, "force blind probes on")
		noKeepProbe    = fs.Bool("no-keep-probes", false, "do not keep passed probes as a second commit")
		isolated       = fs.Bool("isolated-snapshot", false, "isolated single-commit snapshot (for the benchmark)")
		timeoutMin     = fs.Int("timeout", 20, "timeout of one candidate in minutes")
		jsonOut        = fs.Bool("json", false, "print the report as JSON")
		frozen         multiFlag
		skillNames     multiFlag
	)
	fs.Var(&frozen, "frozen-tests", "frozen test files (repeatable or comma-separated)")
	fs.Var(&skillNames, "skill", "name of a skill to inject into the task text (repeatable or comma-separated)")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	// Класс проверяется сразу после разбора флагов: до любых действий и расхода токенов.
	if err := store.ValidateClass(*taskClass); err != nil {
		fmt.Fprintf(os.Stderr, "fibe run: %v\n", err)
		return 2
	}

	if *gateTimeoutMin < 0 {
		fmt.Fprintf(os.Stderr, "fibe run: --gate-timeout must not be negative: %d\n", *gateTimeoutMin)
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
			fmt.Fprintf(os.Stderr, "fibe run: read --spec %s: %v\n", *specPath, rErr)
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

	// --pkgs превращается в гейт в ядре: там известен набор проекта (только go).
	gCmd := strings.TrimSpace(*gateCmd)

	globalDir, _ := config.GlobalDir()
	cfg, err := config.Load(globalDir, absRepo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fibe run: load config: %v\n", err)
		return 1
	}

	// Песочница собирается до любых действий прогона: отказ не создаёт .fibe.
	ctx, stop := signalContext(context.Background(), onSignalNotice)
	defer stop()
	var sbx sandbox.Env
	if *sandboxFlag {
		ok := false
		sbx, ok = sandboxEnvFor(ctx, "run", cfg, os.Stderr)
		if !ok {
			if ctx.Err() != nil {
				return 130
			}
			return 1
		}
	}

	var keepProbes *bool
	if *noKeepProbe {
		f := false
		keepProbes = &f
	}

	// Контекст с сигналами: stop вызываем на выходе команды, повторный Ctrl-C во
	// время остановки дочерних процессов поглощается.

	eng := newEngine()
	rep, err := eng.RunTask(ctx, run.RunSpec{
		TaskID:           *taskID,
		RepoRoot:         absRepo,
		TaskPrompt:       prompt,
		Class:            *taskClass,
		BaseRef:          *baseRef,
		GateCmd:          gCmd,
		Pkgs:             strings.TrimSpace(*pkgs),
		Project:          strings.TrimSpace(*project),
		GateMode:         gate.Mode(*gateMode),
		FrozenTests:      frozen,
		Slider:           slider,
		N:                *n,
		ForceProbes:      *forceProbes,
		KeepProbes:       keepProbes,
		IsolatedSnapshot: *isolated,
		AgentTimeout:     time.Duration(*timeoutMin) * time.Minute,
		GateTimeout:      time.Duration(*gateTimeoutMin) * time.Minute,
		Skills:           skillNames,
		SkillRoots:       skillRoots(absRepo),
		Config:           cfg,
		Sandbox:          sbx,
		OnEvent:          printEventProgress(),
	})

	if rep != nil {
		if *jsonOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
		} else {
			printRunSummary(rep)
		}
		if note := journalNote(rep); note != "" {
			fmt.Fprintln(os.Stderr, note)
		}
		writeSelectHint(os.Stderr, rep, err)
	}
	interrupted := ctx.Err() != nil
	if err != nil {
		printCmdError(os.Stderr, "fibe run", err)
		return runExitCode(rep, err, interrupted)
	}
	return runExitCode(rep, nil, interrupted)
}

// cmdSelect реализует подкоманду fibe select [флаги] <task-id> (либо --id):
// повторный выбор судьи по артефактам .fibe/runs/<task-id> без локального роя.
func cmdSelect(args []string) int {
	fs := flag.NewFlagSet("select", flag.ContinueOnError)
	var (
		repoDir    = fs.String("repo", ".", "git repository root")
		specPath   = fs.String("spec", "", "path to the task specification file (overrides task.md of the run)")
		timeoutMin = fs.Int("timeout", 20, "timeout of the judge call in minutes")
		jsonOut    = fs.Bool("json", false, "print the report as JSON")
	)
	fs.String("id", "", "task identifier (alternative to the positional argument)")

	id, parseErr := parseSelectArgs(fs, args)
	if parseErr != nil {
		printCmdError(os.Stderr, "fibe select", parseErr)
		return 2
	}
	if id == "" {
		fmt.Fprintln(os.Stderr, "fibe select: pass <task-id> as a positional argument or with --id")
		return 2
	}

	absRepo, err := filepath.Abs(*repoDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fibe select: %v\n", err)
		return 1
	}

	prompt := ""
	if *specPath != "" {
		data, rErr := os.ReadFile(*specPath)
		if rErr != nil {
			fmt.Fprintf(os.Stderr, "fibe select: read --spec %s: %v\n", *specPath, rErr)
			return 1
		}
		prompt = string(data)
	}

	globalDir, _ := config.GlobalDir()
	cfg, err := config.Load(globalDir, absRepo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fibe select: load config: %v\n", err)
		return 1
	}

	ctx, stop := signalContext(context.Background(), onSignalNotice)
	defer stop()

	eng := newEngine()
	rep, err := eng.SelectTask(ctx, run.SelectSpec{
		RepoRoot:     absRepo,
		TaskID:       id,
		TaskPrompt:   prompt,
		AgentTimeout: time.Duration(*timeoutMin) * time.Minute,
		Config:       cfg,
		OnEvent:      printEventProgress(),
	})

	if rep != nil {
		if *jsonOut {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
		} else {
			printRunSummary(rep)
		}
		if note := journalNote(rep); note != "" {
			fmt.Fprintln(os.Stderr, note)
		}
		writeSelectHint(os.Stderr, rep, err)
	}
	interrupted := ctx.Err() != nil
	if err != nil {
		printCmdError(os.Stderr, "fibe select", err)
		return runExitCode(rep, err, interrupted)
	}
	return runExitCode(rep, nil, interrupted)
}

// probeTamperNote возвращает строку сводки о проигнорированных изменениях probe_author
// в файлах базы (пустая строка, если их нет или зонды не запускались).
func probeTamperNote(rep *run.RunReport) string {
	if rep == nil || rep.Probes == nil || len(rep.Probes.TamperedFiles) == 0 {
		return ""
	}
	return fmt.Sprintf("Changes by probe_author in base files were ignored: %s", strings.Join(rep.Probes.TamperedFiles, ", "))
}

// testAuthorNotes возвращает строки сводки о шаге test_author (nil, если шаг не выполнялся).
func testAuthorNotes(rep *run.RunReport) []string {
	if rep == nil || rep.TestAuthor == nil {
		return nil
	}
	var notes []string
	for _, d := range rep.TestAuthor.Errors {
		notes = append(notes, fmt.Sprintf("test_author: %s:%d: %s", d.File, d.Line, d.Message))
	}
	for _, a := range rep.TestAuthor.Attempts {
		if a.Fix || a.Fallback || (rep.Mode != nil && rep.Mode.TestAuthor != "") {
			role := "test_author"
			if a.Fallback {
				role += " fallback"
			}
			if a.Fix {
				role += " fix"
			}
			result := "rejected: " + a.Failure
			if a.Accepted {
				result = "accepted on base"
				if !a.Fix {
					result = "tests " + strings.Join(a.Files, ", ")
				} else if rep.TestAuthor.Rechecked {
					result = "fixed " + strings.Join(a.Files, ", ")
				}
			}
			notes = append(notes, fmt.Sprintf("%s (%s, attempt %d, %s): %s", role, a.Lane, a.Attempt, a.ProfileName, result))
		} else if a.Accepted {
			notes = append(notes, fmt.Sprintf("test_author (%s, attempt %d): tests %s", a.Lane, a.Attempt, strings.Join(a.Files, ", ")))
		} else {
			notes = append(notes, fmt.Sprintf("test_author (%s, attempt %d) rejected: %s", a.Lane, a.Attempt, a.Failure))
		}
		if len(a.IgnoredFiles) > 0 {
			notes = append(notes, fmt.Sprintf("Changes by test_author outside the new tests were discarded: %s", strings.Join(a.IgnoredFiles, ", ")))
		}
	}
	if strings.HasPrefix(rep.Error, "test_author:") {
		notes = append(notes, rep.Error)
	}
	return notes
}

// summaryGate — статус гейта в строке итога: прерванный сигналом платный кандидат
// показывается как gate=interrupted, остальные — прежнее true|false.
func summaryGate(passed, interrupted bool) string {
	if interrupted {
		return "interrupted"
	}
	if passed {
		return "true"
	}
	return "false"
}

func printRunSummary(rep *run.RunReport) {
	fmt.Printf("Task: %s | Status: %s | Slider: %s | Time: %.1f s\n", rep.TaskID, rep.Status, rep.Slider, rep.WallSeconds)
	if rep.Sandbox != nil {
		fmt.Printf("sandbox: %s %s\n", rep.Sandbox.Runtime, rep.Sandbox.Image)
	}
	for _, note := range testAuthorNotes(rep) {
		fmt.Println(note)
	}
	for _, note := range skillNotes(rep) {
		fmt.Println(note)
	}
	if rep.Stand != nil {
		fmt.Printf("Local model: %s (family=%s, optimal_jobs=%d)\n", rep.Stand.ModelID, rep.Stand.Family, rep.Stand.OptimalJobs)
		if rep.Stand.Warning != "" {
			fmt.Printf("Warning: %s\n", rep.Stand.Warning)
		}
	}
	for _, c := range rep.Candidates {
		fmt.Printf("  c%d [%s/%s]: gate=%s dq=%q lines=%d turns=%d dur=%s\n",
			c.Index, c.Lens, c.Model, summaryGate(c.GatePassed, c.GateInterrupted), c.DQ, c.DiffLines, c.Turns, c.Duration.Round(time.Second))
	}
	if rep.Repair != nil {
		fmt.Printf("  repair1: gate=%v dq=%q lines=%d\n", rep.Repair.GatePassed, rep.Repair.DQ, rep.Repair.DiffLines)
	}
	if rep.RepairError != "" {
		fmt.Printf("  repair(1): error: %s\n", rep.RepairError)
	}
	// Причина пропуска платной эскалации (design untrusted-repo-edges §4).
	if rep.EscalationSkipped != "" {
		fmt.Printf("  escalate(1): skipped: %s\n", rep.EscalationSkipped)
	}
	if rep.Escalated {
		if rep.Escalation != nil {
			fmt.Printf("  escalate(1) [%s]: gate=%s dq=%q lines=%d\n", rep.Escalation.Model, summaryGate(rep.Escalation.GatePassed, rep.Escalation.GateInterrupted), rep.Escalation.DQ, rep.Escalation.DiffLines)
		} else {
			fmt.Printf("  escalate(1): no result (paid call counted)\n")
		}
	}
	// Оплаченные патчи с прерванным гейтом: путь к каждому (кандидаты по порядку, затем эскалация).
	for _, c := range rep.Candidates {
		if c.GateInterrupted {
			fmt.Printf("  paid patch kept (gate not finished): %s\n", filepath.Join(rep.RunDir, fmt.Sprintf("c%d.patch", c.Index)))
		}
	}
	if rep.Escalation != nil && rep.Escalation.GateInterrupted {
		fmt.Printf("  paid patch kept (gate not finished): %s\n", filepath.Join(rep.RunDir, "escalate.patch"))
	}
	if rep.Judge != nil {
		fmt.Printf("Judge: verdict=%s winner=#%d (%s)\n", rep.Judge.Verdict, rep.Judge.WinnerIndex, rep.Judge.Summary)
	}
	if rep.AuthorFamily != "" {
		fmt.Printf("Winner author: family=%s\n", rep.AuthorFamily)
	}
	if rep.AdvisoryCritic != "" {
		fmt.Printf("Advisory critic (no veto): %s\n", rep.AdvisoryCritic)
	}
	for _, note := range reviewNotes(rep) {
		fmt.Println(note)
	}
	if rep.Branch != "" {
		fmt.Printf("Branch: %s (commits: %d) | Paid calls: %d | Artifacts: %s\n", rep.Branch, rep.BranchCommits, rep.PaidCalls, rep.RunDir)
	}
	if note := probeTamperNote(rep); note != "" {
		fmt.Println(note)
	}
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	repoDir := fs.String("repo", ".", "repository root")
	gateCmd := fs.String("gate", "", "gate command to check")
	gateTimeoutMin := fs.Int("gate-timeout", 0, "gate timeout in minutes (0 — gate_timeout_min from the config, otherwise 5)")
	sandboxFlag := fs.Bool("sandbox", false, "check the sandbox and run the gate in a container without network")
	cheap := fs.Bool("cheap", false, "check only what fibe run --cheap needs: claude is not required with the native executor")
	jsonOut := fs.Bool("json", false, "print as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *gateTimeoutMin < 0 {
		fmt.Fprintf(os.Stderr, "fibe doctor: --gate-timeout must not be negative: %d\n", *gateTimeoutMin)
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
		fmt.Fprintf(os.Stderr, "fibe doctor: load config: %v\n", err)
		return 1
	}
	ctx, stop := signalContext(context.Background(), onSignalNotice)
	defer stop()

	eng := run.NewEngine(nil, nil)
	timeout := time.Duration(*gateTimeoutMin) * time.Minute
	// Обе ветки идут через DoctorWith; Sandbox задаётся только при --sandbox.
	opts := run.DoctorOptions{
		RepoRoot:    absRepo,
		Config:      cfg,
		GateCmd:     *gateCmd,
		GateTimeout: timeout,
		Cheap:       *cheap,
	}
	if *sandboxFlag {
		// С песочницей гейт на машине не запускается.
		sbxE, ok := sandboxEnvFor(ctx, "doctor", cfg, os.Stderr)
		if !ok {
			if ctx.Err() != nil {
				return 130
			}
			return 1
		}
		opts.Sandbox = sbxE
	}
	rep := eng.DoctorWith(ctx, opts)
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
	if ctx.Err() != nil {
		return 130
	}
	if !rep.OK {
		return 1
	}
	return 0
}
