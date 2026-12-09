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
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/store"
)

func main() {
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
  fibe plan [флаги] "<задача>"  — построить и проверить план задачи (платный планировщик)
  fibe do   [флаги] "<задача>"  — план + прогон роя (или --plan <файл>)
  fibe run    [флаги]           — прямой запуск роя без LLM-планера
  fibe select [флаги] <task-id> — повторный выбор судьи по артефактам .fibe/runs/<task-id>/
  fibe doctor [флаги]           — проверка стенда (/v1/models), CLI и гейта
  fibe bench  [флаги]           — бенчмарк набора задач: fibe bench --tasks <jsonl> --repo <git> [--json];
                                  сравнение с эталоном: fibe bench compare <эталон> <текущий>
  fibe report [флаги]           — статистика журнала прогонов по классам задач и моделям
  fibe skills  [флаги]          — найденные SKILL.md, триггеры, статус allow_shell`)
}

// formatEvent рендерит одно событие прогресса в одну строку для stderr (локальное время ЧЧ:ММ:СС).
func formatEvent(ev run.Event) string {
	ts := ev.Time.Local().Format("15:04:05")
	switch ev.Kind {
	case run.EventStageStart:
		return fmt.Sprintf("[%s] шаг: %s", ts, ev.Stage)
	case run.EventCandidateStart:
		return fmt.Sprintf("[%s] c%d [%s] старт", ts, ev.Index, ev.Lens)
	case run.EventCandidateDone:
		if ev.Candidate == nil {
			return fmt.Sprintf("[%s] c%d [%s] итог: нет данных", ts, ev.Index, ev.Lens)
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
	case run.EventTaskDone:
		line := fmt.Sprintf("[%s] задача завершена: %s", ts, ev.Status)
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
	fmt.Fprintln(os.Stderr, "fibe: получен сигнал, останавливаю дочерние процессы…")
}

// selectHint возвращает подсказку о повторном выборе для статуса JUDGE_UNAVAILABLE
// (для остальных статусов — пустая строка).
func selectHint(rep *run.RunReport) string {
	if rep == nil || rep.Status != run.StatusJudgeUnavailable {
		return ""
	}
	reason := rep.JudgeUnavailable
	if strings.TrimSpace(reason) == "" {
		reason = "судья вернул отказ"
	}
	return fmt.Sprintf("Судья недоступен: %s\nПовторный выбор по сохранённым патчам: fibe select %s", reason, rep.TaskID)
}

// unsavedReportNote возвращает предупреждение для статуса JUDGE_UNAVAILABLE,
// когда ошибка включает сбой сохранения артефактов; иначе — пустую строку.
// Решение о повторном выборе остаётся за человеком (D-015).
func unsavedReportNote(rep *run.RunReport, err error) string {
	if rep == nil || rep.Status != run.StatusJudgeUnavailable || !errors.Is(err, run.ErrSaveArtifacts) {
		return ""
	}
	return fmt.Sprintf("Внимание: артефакты прогона сохранены не полностью. Фактически платных вызовов: %d из %d; перед повторным выбором сверьте paid_calls в %s",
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
func printEventProgress() func(run.Event) {
	return func(ev run.Event) {
		fmt.Fprintln(os.Stderr, formatEvent(ev))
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
		return "", fmt.Errorf("лишние аргументы: %s", strings.Join(fs.Args(), " "))
	}
	if idFlag() != "" {
		return "", fmt.Errorf("лишние аргументы: %s", id)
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
// для команд с флагом --sandbox (design add-sandbox §11). Пустой sandbox.image —
// сообщение в stderr и ok == false (вызывающий завершается кодом 1 до любых
// действий прогона). ModCache — вывод go env GOMODCACHE (сбой — без кэша
// модулей); кэш сборки — <кэш пользователя>/fibe/sandbox/gocache с правами 0700.
func sandboxEnvFor(cmd string, cfg *config.Config, stderr io.Writer) (sandbox.Env, bool) {
	if cfg == nil || strings.TrimSpace(cfg.Sandbox.Image) == "" {
		fmt.Fprintf(stderr, "fibe %s: --sandbox: в общем конфиге не задан sandbox.image\n", cmd)
		return nil, false
	}
	userCache, uErr := os.UserCacheDir()
	if uErr != nil {
		fmt.Fprintf(stderr, "fibe %s: --sandbox: каталог пользовательского кэша: %v\n", cmd, uErr)
		return nil, false
	}
	buildCache := filepath.Join(userCache, "fibe", "sandbox", "gocache")
	if mErr := os.MkdirAll(buildCache, 0o700); mErr != nil {
		fmt.Fprintf(stderr, "fibe %s: --sandbox: создание каталога кэша сборки %s: %v\n", cmd, buildCache, mErr)
		return nil, false
	}
	opts := sandbox.Options{
		Runtime:    cfg.Sandbox.Runtime,
		Image:      cfg.Sandbox.Image,
		BuildCache: buildCache,
		UID:        os.Getuid(),
		GID:        os.Getgid(),
	}
	if out, pErr := proc.Run(context.Background(), "", nil, nil, proc.DefaultGracePeriod, "go", "env", "GOMODCACHE"); pErr == nil {
		opts.ModCache = strings.TrimSpace(string(out.Stdout))
	}
	env, err := sandbox.NewContainer(opts)
	if err != nil {
		fmt.Fprintf(stderr, "fibe %s: --sandbox: %v\n", cmd, err)
		return nil, false
	}
	return env, true
}

func cmdRun(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var (
		taskID         = fs.String("id", "", "идентификатор задачи (по умолчанию t-<timestamp>)")
		repoDir        = fs.String("repo", ".", "корень git-репозитория")
		specPath       = fs.String("spec", "", "путь к файлу спецификации задачи")
		promptText     = fs.String("prompt", "", "текст задачи напрямую")
		baseRef        = fs.String("base", "HEAD", "базовая git-ссылка")
		pkgs           = fs.String("pkgs", "", "пакеты Go для дефолтного гейта (например, ./internal/core/gate)")
		taskClass      = fs.String("class", "", "класс задачи: bugfix | feature | refactor | test | config_docs | perf_sec")
		gateCmd        = fs.String("gate", "", "явная команда гейта")
		gateMode       = fs.String("gate-mode", string(gate.ModeRedGreen), "режим гейта: red_green | regression")
		gateTimeoutMin = fs.Int("gate-timeout", 0, "срок гейта в минутах (0 — gate_timeout_min из конфига, иначе 5)")
		sandboxFlag    = fs.Bool("sandbox", false, "исполнять код кандидата в одноразовом контейнере без сети (sandbox из общего конфига)")
		n              = fs.Int("n", 0, "число локальных кандидатов (0 = по ползунку)")
		cheap          = fs.Bool("cheap", false, "режим --cheap (без судьи)")
		balanced       = fs.Bool("balanced", false, "режим --balanced (по умолчанию)")
		quality        = fs.Bool("quality", false, "режим --quality (+1 Sonnet кандидат, всегда зонды)")
		forceProbes    = fs.Bool("probes", false, "принудительно включить слепые зонды")
		noKeepProbe    = fs.Bool("no-keep-probes", false, "не сохранять прошедшие зонды вторым коммитом")
		isolated       = fs.Bool("isolated-snapshot", false, "изолированный однокоммитный снимок (для бенчмарка)")
		timeoutMin     = fs.Int("timeout", 20, "таймаут одного кандидата в минутах")
		jsonOut        = fs.Bool("json", false, "вывести отчёт в формате JSON")
		frozen         multiFlag
		skillNames     multiFlag
	)
	fs.Var(&frozen, "frozen-tests", "замороженные тестовые файлы (можно повторять или через запятую)")
	fs.Var(&skillNames, "skill", "имя скилла для внедрения в текст задачи (можно повторять или через запятую)")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	// Класс проверяется сразу после разбора флагов: до любых действий и расхода токенов.
	if err := store.ValidateClass(*taskClass); err != nil {
		fmt.Fprintf(os.Stderr, "fibe run: %v\n", err)
		return 2
	}

	if *gateTimeoutMin < 0 {
		fmt.Fprintf(os.Stderr, "fibe run: --gate-timeout должен быть неотрицательным: %d\n", *gateTimeoutMin)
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

	// Песочница собирается до любых действий прогона: отказ не создаёт .fibe.
	var sbx sandbox.Env
	if *sandboxFlag {
		ok := false
		sbx, ok = sandboxEnvFor("run", cfg, os.Stderr)
		if !ok {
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
	ctx, stop := signalContext(context.Background(), onSignalNotice)
	defer stop()

	eng := run.NewEngine(nil, nil).WithJournal(openJournal())
	rep, err := eng.RunTask(ctx, run.RunSpec{
		TaskID:           *taskID,
		RepoRoot:         absRepo,
		TaskPrompt:       prompt,
		Class:            *taskClass,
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
		repoDir    = fs.String("repo", ".", "корень git-репозитория")
		specPath   = fs.String("spec", "", "путь к файлу спецификации задачи (переопределяет task.md прогона)")
		timeoutMin = fs.Int("timeout", 20, "таймаут вызова судьи в минутах")
		jsonOut    = fs.Bool("json", false, "вывести отчёт в формате JSON")
	)
	fs.String("id", "", "идентификатор задачи (альтернатива позиционному аргументу)")

	id, parseErr := parseSelectArgs(fs, args)
	if parseErr != nil {
		printCmdError(os.Stderr, "fibe select", parseErr)
		return 2
	}
	if id == "" {
		fmt.Fprintln(os.Stderr, "fibe select: укажите <task-id> позиционным аргументом или через --id")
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
			fmt.Fprintf(os.Stderr, "fibe select: чтение --spec %s: %v\n", *specPath, rErr)
			return 1
		}
		prompt = string(data)
	}

	globalDir, _ := config.GlobalDir()
	cfg, err := config.Load(globalDir, absRepo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fibe select: загрузка конфига: %v\n", err)
		return 1
	}

	ctx, stop := signalContext(context.Background(), onSignalNotice)
	defer stop()

	eng := run.NewEngine(nil, nil).WithJournal(openJournal())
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
	return fmt.Sprintf("Изменения probe_author в файлах базы проигнорированы: %s", strings.Join(rep.Probes.TamperedFiles, ", "))
}

// testAuthorNotes возвращает строки сводки о шаге test_author (nil, если шаг не выполнялся).
func testAuthorNotes(rep *run.RunReport) []string {
	if rep == nil || rep.TestAuthor == nil {
		return nil
	}
	var notes []string
	for _, a := range rep.TestAuthor.Attempts {
		if a.Accepted {
			notes = append(notes, fmt.Sprintf("test_author (%s, попытка %d): тесты %s", a.Lane, a.Attempt, strings.Join(a.Files, ", ")))
		} else {
			notes = append(notes, fmt.Sprintf("test_author (%s, попытка %d) отклонён: %s", a.Lane, a.Attempt, a.Failure))
		}
		if len(a.IgnoredFiles) > 0 {
			notes = append(notes, fmt.Sprintf("Изменения test_author вне новых тестов отброшены: %s", strings.Join(a.IgnoredFiles, ", ")))
		}
	}
	return notes
}

func printRunSummary(rep *run.RunReport) {
	fmt.Printf("Задача: %s | Статус: %s | Ползунок: %s | Время: %.1f с\n", rep.TaskID, rep.Status, rep.Slider, rep.WallSeconds)
	if rep.Sandbox != nil {
		fmt.Printf("песочница: %s %s\n", rep.Sandbox.Runtime, rep.Sandbox.Image)
	}
	for _, note := range testAuthorNotes(rep) {
		fmt.Println(note)
	}
	for _, note := range skillNotes(rep) {
		fmt.Println(note)
	}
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
	if rep.RepairError != "" {
		fmt.Printf("  repair(1): ошибка: %s\n", rep.RepairError)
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
	if note := probeTamperNote(rep); note != "" {
		fmt.Println(note)
	}
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	repoDir := fs.String("repo", ".", "корень репозитория")
	gateCmd := fs.String("gate", "", "команда гейта для проверки")
	gateTimeoutMin := fs.Int("gate-timeout", 0, "срок гейта в минутах (0 — gate_timeout_min из конфига, иначе 5)")
	sandboxFlag := fs.Bool("sandbox", false, "проверять песочницу и запускать гейт в контейнере без сети")
	jsonOut := fs.Bool("json", false, "вывести в JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *gateTimeoutMin < 0 {
		fmt.Fprintf(os.Stderr, "fibe doctor: --gate-timeout должен быть неотрицательным: %d\n", *gateTimeoutMin)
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
	ctx, stop := signalContext(context.Background(), onSignalNotice)
	defer stop()

	eng := run.NewEngine(nil, nil)
	timeout := time.Duration(*gateTimeoutMin) * time.Minute
	var rep *run.DoctorReport
	if *sandboxFlag {
		// С песочницей гейт на машине не запускается: вызывается только DoctorWith.
		sbxE, ok := sandboxEnvFor("doctor", cfg, os.Stderr)
		if !ok {
			return 1
		}
		rep = eng.DoctorWith(ctx, run.DoctorOptions{
			RepoRoot:    absRepo,
			Config:      cfg,
			GateCmd:     *gateCmd,
			GateTimeout: timeout,
			Sandbox:     sbxE,
		})
	} else {
		rep = eng.Doctor(ctx, absRepo, cfg, *gateCmd, timeout)
	}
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
