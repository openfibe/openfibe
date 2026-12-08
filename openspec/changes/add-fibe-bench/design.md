## Context

- Эксперимент (`experiment/`) гоняется shell-скриптами. `mine-tasks.sh` пишет `results/tasks*.jsonl`. `best-of.sh` по задаче собирает базу (`c^` плюс тесты из `c`), делает снимок `git archive` + `git init`, запускает N агентов и гейт; победителя выбирает по `min(diff_lines)`. `summarize.sh` считает `pass@1`, `pass@N`, DQ, таймауты и медианы.
- Движок `run.Engine.RunTask` (`internal/core/run`) делает полный цикл: стенд, RED, заморозка, рой, зонды, судья, repair, эскалация, артефакты. Журнал подключается только через `WithJournal`; без него `recordJournal` ничего не делает.
- `gitx.Repo.createIsolatedSnapshot` (неэкспортируемый) уже делает однокоммитный снимок для кандидатов (`IsolatedSnapshot`).
- Исполнитель локальной полосы задаёт `Profile.Executor` (`""`/`cli`/`native`); `RunReport.LocalExecutor` берётся из локального профиля (D-033).

## Goals / Non-Goals

**Goals:** `fibe bench` прогоняет набор задач через настоящий движок на выбранном исполнителе, пишет `bench.json` и сравнивает его с эталоном по порогам критерия v1b.

**Non-Goals:**
- параллельный прогон задач (параллелизм — внутри задачи, `optimal_jobs`);
- продолжение прерванного бенча (`--resume`);
- добыча задач (`mine-tasks.sh` остаётся);
- статистическая значимость: пороги фиксированные, решение «шум или просадка» остаётся за человеком по таблице;
- удаление скриптов `experiment/*.sh`.

## Decisions

1. **`gitx`: снимок задачи.** Функция `func (r *Repo) TaskSnapshot(ctx context.Context, dstDir, baseRef, overlayRef string, overlayPaths []string) (string, error)`:
   - `dstDir` не существует или пуст, иначе ошибка;
   - `git archive --format=tar <baseRef>`, распаковка общим `extractTar`;
   - каждый путь из `overlayPaths` — `git cat-file blob <overlayRef>:<путь>`, файл пишется с правами 0644, родительские каталоги создаются; путь, которого нет в `overlayRef`, — ошибка с путём;
   - `git init -q`, `git add -A`, коммит `base` с автором `openfibe` (как в `createIsolatedSnapshot`);
   - возвращает SHA коммита.

   Пути проверяет загрузчик задач, функция дополнительно отвергает абсолютные пути и пути с `..`. Исходный репозиторий только читается (`archive`, `cat-file`).
2. **`run`: `RunSpec.ExecutorOverride string`.**
   - Проверка в `RunTask` сразу после `ValidateClass`: допустимы `""`, `config.ExecutorCLI`, `config.ExecutorNative`; иначе ошибка `fibe run: неизвестный исполнитель %q`.
   - В `runTask` после `resolveProfiles`: `if spec.ExecutorOverride != "" { localProf.Executor = spec.ExecutorOverride }`. Платный профиль не трогается.
   - Всё, что строится из `localProf` (кандидаты, repair, `test_author`, критик, `LocalExecutor`), получает новый исполнитель без отдельных правок.
3. **Пакет `internal/core/bench`:**
   - `task.go`: `Task` (JSON-поля как у `mine-tasks.sh`), `LoadTasks(r io.Reader) ([]Task, error)`, проверка по требованию «Проверка задачи бенча». Ошибка набора начинается с `строка N: ` (N — номер строки файла с 1). Регулярные выражения: коммит `^[0-9a-f]{7,40}$`, пакет `^\./[A-Za-z0-9_./-]*$` плюс запрет компонента `..`; для `./...` компоненты `...` разрешены.
   - `prompt.go`: `Prompt(Task) string`, `GateCmd(Task) string`. Шаблон текста — из `best-of.sh` без строки «правила репозитория — в AGENTS.md»: в чужом репозитории задач `AGENTS.md` может не быть. Трейлеры убираются построчно по префиксу без учёта регистра.
   - `bench.go`:
     - `TaskRunner` — узкий интерфейс `RunTask(ctx, run.RunSpec) (*run.RunReport, error)`, его реализует `*run.Engine`;
     - `Options{TasksPath, SrcRepo, OutDir, Executor string; Slider run.Slider; N int; AgentTimeout, GateTimeout time.Duration; Config *config.Config; OnTaskDone func(i, total int, tr TaskResult)}`;
     - `Run(ctx, TaskRunner, []Task, Options) (*Result, error)`.
   - `metrics.go`: `TaskResult`, `Summary`, `Summarize([]TaskResult) Summary`, `taskResult(id string, rep *run.RunReport, err error) TaskResult`.
   - `compare.go`: `Comparison`, `Check`, `Compare(baseline, current *Result) (*Comparison, error)`.
   - `file.go`: `ReadResult(path)`, `writeResult(path, *Result)` — временный файл в том же каталоге, затем `os.Rename`; права 0644 (в файле нет вывода агентов).
4. **`bench.Run` по шагам:**
   - привести `OutDir` и `SrcRepo` к абсолютным путям: движок запускает git с `cmd.Dir = RepoRoot`, и относительный путь удвоился бы (ревью `ddd5b80`);
   - проверить и создать `OutDir` (новый или пустой, иначе ошибка до первой задачи);
   - на каждую задачу: проверить `ctx.Err()`, затем снимок в `OutDir/tasks/<id>/repo` и `RunTask`. Параметры `RunSpec` — из требования «Прогон задачи бенча»: `TaskPrompt = Prompt(t)`, `GateCmd = GateCmd(t)`, `KeepProbes = false`, `Config = opts.Config`;
   - после каждой задачи — `OnTaskDone` и атомарная запись `bench.json`;
   - отменённый во время задачи контекст: задача пишется со статусом `INTERRUPTED`, `Result.Interrupted = true`, цикл прерывается, `Run` возвращает результат без ошибки.

   Ошибка самого бенча (каталог, запись `bench.json`) возвращается ошибкой, результат при этом сохранён до последней задачи.
5. **`TaskResult`** (JSON): `id`, `status`, `error,omitempty`, `run_dir`, `candidates`, `green`, `dq`, `timed_out`, `candidate_sec []float64`, `judge_verdict,omitempty`, `judge_accepted`, `probes_total`, `probes_passed`, `wall_sec`, `paid_calls`, `local_in_tokens`, `local_out_tokens`.
   - Кандидаты — только `Lane == free` из `rep.Candidates`; repair и эскалация в кандидаты не входят.
   - `judge_verdict` и `judge_accepted` берутся только из настоящего вердикта: `rep.Judge != nil && !rep.Judge.Unjudged` (синтетический вердикт `--cheap` — не вердикт, живая проверка `c9a3589`); `judge_accepted` — `Verdict == "winner" && WinnerIndex > 0`.
   - Зонды — как в `journalEntry`: `len(Probes.FileNames)` и число `pass` у `rep.WinnerIndex`.
   - `error` — ошибка снимка или `RunTask`. Если отчёт есть, его поля всё равно переносятся.
6. **`Summary`:** `tasks`, `errors`, `candidates`, `green`, `pass_at_1`, `pass_at_n`, `dq`, `timed_out`, `judged`, `judge_accepted`, `judge_accept_rate *float64,omitempty`, `probes_total`, `probes_passed`, `probe_completeness *float64,omitempty`, `median_task_sec *float64,omitempty`, `median_candidate_sec *float64,omitempty`, `paid_calls`.
   - Считается по задачам без `error`; `tasks` — их число, `errors` — число остальных.
   - `pass_at_1` и `pass_at_n` — тоже `*float64,omitempty`: нулевой знаменатель даёт отсутствие значения.
   - Медиана чётного числа значений — среднее двух средних.
7. **`Result`** (`bench.json`): `executor`, `slider`, `n`, `tasks_path`, `src_repo`, `started_at`, `interrupted`, `tasks []TaskResult`, `summary`, `comparison,omitempty`.
   - `executor` — `opts.Executor`; если пусто — `LocalExecutor` первого отчёта, где он есть; иначе `""`.
   - Сводка пересчитывается при каждой записи.
8. **`Compare`:**
   - разный `slider` — ошибка; нет общих задач — ошибка «нет общих задач»;
   - общие задачи — по `id` в порядке эталона; `OnlyBaseline` и `OnlyCurrent` — остальные;
   - сводки сторон пересчитываются `Summarize` по общим задачам.
   - Проверки в порядке: `pass_at_1` (≥), `pass_at_n` (≥), `judge_accept_rate` (≥), `probe_completeness` (≥), `median_task_sec` (≤ эталон × 1,25), `errors` (≤).
   - У каждой проверки статус `ok`, `regression` или `no_data`; `no_data` — значения нет хотя бы с одной стороны. `errors` есть всегда.
   - `OK` — нет ни одной `regression`.
   - `Comparison` (JSON): `common`, `only_baseline`, `only_current`, `baseline`, `current`, `checks`, `ok`.
9. **CLI** (`cmd/fibe/bench.go`):
   - вход: `cmdBench(args, stdout, stderr, benchDeps) int`; лишние позиционные аргументы — код 2;
   - `benchDeps{Runner bench.TaskRunner; Exec executor.Executor; Prober run.StandProber; Config *config.Config}`. `main` передаёт нулевые значения: движок с исполнителем и стендом по умолчанию; конфиг (`config.Load(globalDir, ".")`) грузит `cmdBench` после разбора флагов, сбой — код 1, `bench compare` конфиг не читает;
   - `Runner` не nil — он и прогоняет задачи (тесты CLI); иначе движок создаётся `run.NewEngine(deps.Exec, deps.Prober)` без `WithJournal` (журнал не пишется). Это явный DI без пакетных переменных;
   - `bench compare` — первым аргументом;
   - `--baseline` читается и сверяется по ползунку (`checkSlider`) до первой задачи; сбой — код 1;
   - контекст — общий `signalContext`;
   - строка задачи в `stderr`: `[i/N] <id> <status> green <g>/<n> judge=<verdict|-> <wall>s`, у ошибки — `ошибка: <текст>`;
   - сводка и таблица проверок — простой текст, без ANSI.
10. **Коды выхода:** 0, 4 (просадка), 1, 2, 130 — по требованию. Код 4 не пересекается с кодами `fibe run` (3 — `JUDGE_UNAVAILABLE`).

11. **Публичные имена пакета `bench`** (на них опираются тесты):
    - `Task{ID, Commit, Base, Msg string; Tests, Srcs, Pkgs []string; Red string; Failing []string; FixLines int}` с JSON-тегами `id`, `commit`, `base`, `msg`, `tests`, `srcs`, `pkgs`, `red`, `failing`, `fix_lines`;
    - `LoadTasks`, `Prompt`, `GateCmd`, `TaskRunner`, `Options`, `Run`;
    - `NewTaskResult(id string, rep *run.RunReport, err error) TaskResult`;
    - `TaskResult{ID, Status, Error, RunDir string; Candidates, Green, DQ, TimedOut int; CandidateSec []float64; JudgeVerdict string; JudgeAccepted bool; ProbesTotal, ProbesPassed int; WallSec float64; PaidCalls, LocalInTokens, LocalOutTokens int}`;
    - `Summary{Tasks, Errors, Candidates, Green int; PassAt1, PassAtN *float64; DQ, TimedOut, Judged, JudgeAccepted int; JudgeAcceptRate *float64; ProbesTotal, ProbesPassed int; ProbeCompleteness, MedianTaskSec, MedianCandidateSec *float64; PaidCalls int}`, `Summarize`;
    - `Result{Executor string; Slider run.Slider; N int; TasksPath, SrcRepo string; StartedAt time.Time; Interrupted bool; Tasks []TaskResult; Summary Summary; Comparison *Comparison}`, JSON-теги `executor`, `slider`, `n`, `tasks_path`, `src_repo`, `started_at`, `interrupted`, `tasks`, `summary`, `comparison,omitempty`;
    - `ResultFile = "bench.json"`, `ReadResult(path) (*Result, error)`, `WriteResult(path, *Result) error`;
    - `CheckStatus` с константами `CheckOK = "ok"`, `CheckRegression = "regression"`, `CheckNoData = "no_data"`;
    - `Check{Metric string; Baseline, Current *float64; Status CheckStatus; Rule string}`, JSON-теги `metric`, `baseline`, `current`, `status`, `rule`;
    - метрики: `pass_at_1`, `pass_at_n`, `judge_accept_rate`, `probe_completeness`, `median_task_sec`, `errors`;
    - `Comparison{Common, OnlyBaseline, OnlyCurrent []string; Baseline, Current Summary; Checks []Check; OK bool}`, `Compare(baseline, current *Result) (*Comparison, error)`;
    - `CheckSlider(baseline *Result, slider run.Slider) error`.

    JSON-теги `TaskResult` и `Summary` — из §5 и §6.

## Risks / Trade-offs

- **Шум малой выборки:** 12 задач по 3 кандидата — шаг `pass@1` около 0,03. Строгое «не ниже» может дать просадку на шуме; таблица показывает обе стороны, и решает человек.
- **Стоимость:** при `balanced` с зондами — до трёх платных вызовов на задачу. Эталон `cli` прогоняется один раз, дальше сравнение идёт через `fibe bench compare`.
- **Каталог бенча растёт:** в каждом снимке — копия чужого репозитория. Он лежит в `.fibe/bench` (не отслеживается git'ом), чистит его человек.
