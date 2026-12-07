# Design

## Context

Мотивация — в proposal.md. Текущее состояние кода:

- `run.Engine.RunTask(ctx, RunSpec)` исполняет единственный воркфлоу `best_of_n` со встроенными `test_author` (зелёная база без `--frozen-tests`), зондами, судьёй, `repair(1)` и `escalate(1)`. Потолок платных вызовов задаёт `RunSpec.MaxPaidCalls`: при `<= 0` берётся значение по ползунку (0/4/7).
- `resolveProfiles(cfg, slider)` (`run.go`) при `SliderCheap` не возвращает платный профиль. Планировщику платный профиль нужен при любом ползунке (дизайн §5.8: «Планировщик — Sonnet (1 вызов)» и в `--cheap`).
- Судья (`selector.Judge`) — образец вызова платной модели: отдельное рабочее дерево `repo.CreateWorkspace(... Name: "judge", BaseCommit ...)`, `executor.ModeReadOnly`, `JSONSchema`, отказ агента (`IsError`/`TimedOut`) — ошибка недоступности, ответ — `StructuredOutput` либо `ResultText`.
- `gitx.Repo.ResolveRef(ctx, ref)` даёт SHA базового коммита.
- После `add-journal-store`: `store.Cell` с признаком `Reliable`, `store.Classes`, `run.Journal`, `journalEntry`, поле `RunReport.RunID`. Этот change опирается на них и реализуется после слияния `add-journal-store`.

## Goals / Non-Goals

**Goals:**
- `fibe plan`/`fibe do` строят план одним платным вызовом (до трёх при невалидных ответах в пределах потолка) и исполняют его существующим движком без нового кода роя.
- Ни один токен роя до прохождения валидатора; потолок платных вызовов `fibe do` не превышается.

**Non-Goals:**
- Многошаговые DAG и узлы кроме `best_of_n`, `scheduler`, `fibe review`, `fibe status`.

## Decisions

### §1. Пакет `internal/core/planner`

Пакет зависит только от стандартной библиотеки, `executor` (тип `ExecResult`) и `store` (`Classes`, `Cell`). Ввода-вывода, кроме чтения каталогов в `Validate`, в нём нет.

```go
// Plan — план задачи, построенный планировщиком (дизайн §5.9).
type Plan struct {
	Class     string   `json:"class"`
	Workflow  string   `json:"workflow"`
	GateMode  string   `json:"gate_mode"`
	Pkgs      []string `json:"pkgs"`
	GateCmd   string   `json:"gate_cmd"`
	Task      string   `json:"task"`
	Rationale string   `json:"rationale"`
}

// Saved — план в файле: поля Plan на верхнем уровне плюс контекст планирования.
type Saved struct {
	Plan
	TaskID    string `json:"task_id"`
	Slider    string `json:"slider"`
	BaseSHA   string `json:"base_sha"` // базовый коммит планирования (для сведения, не сверяется)
	PaidCalls int    `json:"paid_calls"`
	Request   string `json:"request"` // исходный текст задачи
}

// WorkflowBestOfN — единственный поддерживаемый в этой версии узел.
const WorkflowBestOfN = "best_of_n"

// DesignWorkflows — узлы дизайна §5.5, ещё не поддерживаемые этой версией.
var DesignWorkflows = []string{"fanout", "integrate", "worker_critic", "solo", "ensemble_review"}

// JSONSchema — строгая схема ответа планировщика: class (enum store.Classes),
// workflow (enum ["best_of_n"]), gate_mode (enum red_green/regression), pkgs (array of string),
// gate_cmd, task, rationale (string); все поля required.
var JSONSchema string // собирается в init-free функции schema() и присваивается при объявлении

// Validate проверяет план против каталога repoDir; nil — план валиден.
func Validate(p Plan, repoDir string) []error

// GateCommand — команда гейта плана: при Pkgs —
// "go build ./... && go vet <pkgs через пробел> && go test -count=1 <pkgs через пробел>", иначе GateCmd.
func (p Plan) GateCommand() string

// Parse разбирает ответ планировщика: StructuredOutput, а если он пуст — ResultText.
func Parse(res executor.ExecResult) (Plan, error)

// PromptInput — всё, что получает планировщик.
type PromptInput struct {
	Request       string
	AgentsMD      string
	Slider        string
	StandModel    string
	OptimalJobs   int
	ConfigGateCmd string       // gate_cmd из конфига (пусто — нет)
	History       []store.Cell // ячейки журнала репозитория (в промпт идут только Reliable)
	PrevErrors    []string     // ошибки предыдущей попытки (пусто на первой)
}

// BuildPrompt строит промпт планировщика.
func BuildPrompt(in PromptInput) string
```

`JSONSchema` объявляется как `var JSONSchema = schema()`. Это инициализация переменной, а не `init()`, так что правило «без `init()`» соблюдено. Схема собирается через `encoding/json` из `store.Classes`, чтобы перечень классов не дублировался.

**Правила `Validate`** (ошибки копятся, порядок — по полям плана):
1. `class` — `store.ValidateClass(class)` и при этом непустой. Пустой: `class: класс задачи обязателен`. Вне перечня: `class: <ошибка ValidateClass>`.
2. `workflow`: `best_of_n` — ок; значение из `DesignWorkflows` — `workflow: узел %q не поддерживается в этой версии (поддерживается: best_of_n)`; иное — `workflow: неизвестный узел %q`.
3. `gate_mode` ∈ {`red_green`, `regression`}, иначе `gate_mode: ожидается red_green или regression, получено %q`.
4. Ровно одно из непустого `pkgs` и непустого `strings.TrimSpace(gate_cmd)`. Оба — `гейт: задайте либо pkgs, либо gate_cmd, а не оба`; ни одного — `гейт: нужен pkgs или gate_cmd`.
5. Каждый пакет `p` из `pkgs`: начинается с `./`; не содержит сегмента `..` (после `filepath.ToSlash`, по `/`); не содержит пробелов и символов `;&|$\`'"<>`. Суффикс `/...` (или сам `./...`) отрезается, и остаток — каталог `filepath.Join(repoDir, rest)`. Если суффикс был, внутри каталога (рекурсивно, кроме `.git`, `.fibe`, `vendor`, `testdata`) должен быть хотя бы один `.go`-файл, иначе — прямо в каталоге. Ошибка называет пакет: `pkgs: %q — <причина>`.
6. `strings.TrimSpace(task) == ""` — `task: текст задачи для роя пуст`.

**`BuildPrompt`** — русский текст в этом порядке:
- роль («Ты планировщик OpenFibe…, читай репозиторий через Read/Grep/Glob, ничего не меняй»);
- `Задача:` + `Request`; `AGENTS.md`, если непуст;
- `Ползунок: <slider>`; `Активная локальная модель: <model> (optimal_jobs=<n>)`;
- перечень классов (`store.Classes`) с подсказкой по каждому; поддерживаемые воркфлоу: `best_of_n — N локальных кандидатов с разными ракурсами, гейт, судья; при зелёной базе в red_green сначала пишется падающий тест (test_author)`;
- правила гейта: `pkgs` — пакеты Go вида `./путь` или `./путь/...`, затронутые задачей; `gate_cmd` — только если в репозитории не Go или задан `ConfigGateCmd` (тогда предложить его дословно); `regression` — только для рефакторинга без изменения поведения;
- блок истории: заголовок `История журнала (только ячейки с достаточными данными):` и по строке на ячейку с `Reliable`: `- <class>/<workflow>/<model>: n=<n>, готово=<READY_FOR_REVIEW>, отбраковка судьёй=<k>, repair=<k>, эскалация=<k>, ср. платных=<x>`. Если таких ячеек нет — ровно строка `Истории с достаточными данными нет.`;
- при непустых `PrevErrors`: `Предыдущий план отвергнут валидатором:` и по строке на ошибку, затем «Исправь и верни план заново».

**Политика (правка по ревью 46b8f7f).** `type Policy struct{ ConfigGateCmd string }` и `CheckPolicy(p Plan, pol Policy) []error`: `regression` при `class` `bugfix`/`feature` — ошибка `gate_mode`; непустой `gate_cmd`, не равный `TrimSpace(ConfigGateCmd)`, — ошибка `gate_cmd`. Пакеты гейта дополнительно проходят белый список `^[A-Za-z0-9._/-]+$` и после `EvalSymlinks` обязаны лежать внутри репозитория. Промпт прямо говорит, что `regression` недопустим для `bugfix`/`feature`, а `gate_cmd` — только из конфигурации.

### §2. Поля отчёта и спецификации прогона

```go
// RunSpec:
EntryMode     string        // "do" для fibe do; пусто — fibe run
PlanPaidCalls int           // вызовы планировщика, потраченные до прогона
Plan          *planner.Saved // исполняемый план (пишется в plan.json каталога прогона)

// RunReport:
EntryMode     string `json:"entry_mode,omitempty"`
PlanPaidCalls int    `json:"plan_paid_calls,omitempty"`
```

`runTask` копирует `EntryMode`/`PlanPaidCalls` в отчёт при его создании. Если `spec.Plan != nil`, сразу после первой записи `task.md` он пишет `plan.json` (`json.MarshalIndent`) в каталог прогона по возможности: ошибка записи не меняет исход, как у прочих необязательных файлов. Сумма `plan.json` в `artifact_sha256` не ставится: `fibe select` его не читает.

`journalEntry`: `EntryMode = rep.EntryMode`, а при пустом — `"run"`; `PaidCalls = rep.PaidCalls + rep.PlanPaidCalls`.

Новый шаг событий `StagePlan Stage = "plan"`: `stage_start` перед первой попыткой планировщика.

### §3. `Engine.PlanTask`

```go
// PlanSpec — входные параметры fibe plan.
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
}

// ErrPlanFailed — планировщик не дал валидного плана (отказ агента или исчерпаны попытки).
var ErrPlanFailed = errors.New("планировщик не построил валидный план")

// PlanTask строит план, сохраняет его в .fibe/plans/<id>.json и возвращает.
func (e *Engine) PlanTask(ctx context.Context, spec PlanSpec) (*planner.Saved, error)
```

Нормализация: пустой `Request` (после `TrimSpace`) — ошибка; `TaskID` по умолчанию `t-<время>`, `Slider` — `balanced`, `BaseRef` — `HEAD`, `AgentTimeout` — 20 мин.

Общее тело с `DoTask` — неэкспортируемая `e.buildPlan(ctx, spec PlanSpec, em *emitter) (*planner.Saved, error)`:
1. `localProf, _, err := resolveProfiles(spec.Config, spec.Slider)` и `_, paidProf, err := resolveProfiles(spec.Config, SliderBalanced)`: платный профиль планировщика берётся при любом ползунке. Если локальный профиль — `local_stand`, опрашивается стенд (`e.prober.Probe`), как в `runTask`, ради модели и `optimal_jobs` для промпта. Ошибка опроса — ошибка `PlanTask`.
2. `baseSHA := repo.ResolveRef(ctx, BaseRef)`; рабочее дерево `repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: id, Name: "plan", BaseCommit: baseSHA})`, `defer Cleanup`. `AGENTS.md` читается из рабочего дерева.
3. `maxAttempts := 1` при `cheap`, иначе `3` (`doCeiling` — `1`/`5`/`8`, так что прогону `balanced`/`quality` остаётся не меньше двух вызовов).
4. Цикл попыток `for attempt := 1; attempt <= maxAttempts; attempt++`. Перед первой попыткой — `em.start(StagePlan)`. Вызов `e.exec.Run(ctx, ExecRequest{WorkDir: ws.Path, Prompt: BuildPrompt(...), Profile: paidProf, Mode: ModeReadOnly, JSONSchema: planner.JSONSchema, Timeout: AgentTimeout})`, затем сразу `used++`: начатый платный вызов учитывается всегда (D-011 c).
   - `ctx.Err() != nil` — `fmt.Errorf("планирование прервано после %d платных вызовов: %w", used, ctx.Err())`.
   - ошибка `Run`, `IsError` или `TimedOut` — `fmt.Errorf("%w: планировщик недоступен после %d платных вызовов: %s", ErrPlanFailed, used, причина)`; ретрая нет: отказ платной полосы (лимит) не лечится повтором.
   - `planner.Parse` с ошибкой — `lastErrs = [ошибка разбора]`; иначе `lastErrs = Validate(plan, ws.Path)`; пусто — успех.
5. Цикл кончился без успеха: `fmt.Errorf("%w: план не прошёл валидатор после %d платных вызовов: %s", ErrPlanFailed, used, strings.Join(lastErrs, "; "))`.
6. Успех: `&planner.Saved{Plan: plan, TaskID: id, Slider: string(slider), BaseSHA: baseSHA, PaidCalls: used, Request: spec.Request}`.

`PlanTask` после `buildPlan` пишет `.fibe/plans/<id>.json` (`MkdirAll` `0o755`, `MarshalIndent`, `0o644`). Ошибка записи возвращается вместе с планом: `saved, fmt.Errorf("запись плана %s: %w", path, err)`. Существующий файл перезаписывается: план с тем же `--id` — новая попытка, как повторный `fibe run`.

### §4. `Engine.DoTask`

```go
// DoSpec — входные параметры fibe do.
type DoSpec struct {
	PlanSpec                     // текст задачи, id, ползунок, конфиг, история, события
	Plan         *planner.Saved   // готовый план (fibe do --plan); nil — строить
	GateTimeout  time.Duration
	ForceProbes  bool
	KeepProbes   *bool
}

func (e *Engine) DoTask(ctx context.Context, spec DoSpec) (*RunReport, error)
```

1. Есть `spec.Plan`: `planner.Validate(spec.Plan.Plan, spec.RepoRoot)`. Ошибки — `nil, fmt.Errorf("%w: сохранённый план невалиден: %s", ErrPlanFailed, ...)`. `planPaid = 0`. `TaskID` берётся из `spec.TaskID`, при пустом — из `spec.Plan.TaskID`, при пустом и там — `t-<время>`. `Slider` — так же: `spec.Slider`, затем `Slider(spec.Plan.Slider)`, затем `balanced`. `cmdDo` передаёт ползунок в `DoSpec.Slider` только при явном флаге. `Request` — `spec.Plan.Request`.
2. Иначе `saved, err := e.buildPlan(...)`. Ошибка — `nil, err` (отчёта нет, журнал не пишется). `.fibe/plans` в `fibe do` не пишется.
3. Текст задачи роя: `plan.Task`; если `Request` непуст, добавляется `"\n\nИсходная формулировка задачи:\n" + Request`.
4. `runMax := doCeiling(slider) - planPaid`; при `cheap` — `0`.
5. `e.RunTask(ctx, RunSpec{TaskID, RepoRoot, TaskPrompt, BaseRef, GateCmd: plan.GateCommand(), GateMode: gate.Mode(plan.GateMode), Slider, MaxPaidCalls: runMax, Class: plan.Class, EntryMode: "do", PlanPaidCalls: planPaid, Plan: saved, AgentTimeout, GateTimeout, ForceProbes, KeepProbes, Config, OnEvent})`.

`RunTask` при `MaxPaidCalls <= 0` берёт потолок по ползунку. Для `cheap` это `0`, как и нужно. Для `balanced`/`quality` `runMax >= 1` по условию цикла §3.

**Правка по ревью 46b8f7f.** `buildPlan` добавляет к ошибкам `Validate` ошибки `CheckPolicy(plan, planPolicy(cfg))`; `DoTask` делает то же для сохранённого плана и до этого проверяет `task_id` файла (`ValidateTaskID`) и ползунок файла (`cheap|balanced|quality`). `ValidateTaskID` (`^[A-Za-z0-9][A-Za-z0-9._-]*$`, без `..`) вызывается в `RunTask`, `PlanTask` и `DoTask` до любых действий. Если `RunTask` вернул ошибку без отчёта, а `planPaid > 0`, план пишется в `.fibe/plans/<id>.json` (`writePlanFile`), а ошибка дополняется `(платных вызовов на план: N; план сохранён: <путь> — повтор без планировщика: fibe do --plan <путь>)`.

### §5. `cmd/fibe`

Новый файл `cmd/fibe/plan.go`:

```go
// cmdPlan реализует fibe plan [флаги] "<текст задачи>".
func cmdPlan(args []string, stdout, stderr io.Writer) int
// cmdDo реализует fibe do [флаги] ("<текст задачи>" | --plan <файл>).
func cmdDo(args []string, stdout, stderr io.Writer) int
// planSummary — текстовая сводка плана для stdout.
func planSummary(s *planner.Saved) string
```

Флаги `fibe plan`: `--id`, `--repo` (`.`), `--base` (`HEAD`), `--spec <файл>`, `--cheap`/`--balanced`/`--quality`, `--timeout` (мин, 20), `--json`. Текст задачи — `strings.Join(fs.Args(), " ")`, а с `--spec` — содержимое файла (при обоих — склеиваются через пустую строку, как у `fibe run --prompt` + `--spec`). Пустой текст — `fibe plan: нужен текст задачи (аргументом или --spec)`, код `2`.

Флаги `fibe do`: те же плюс `--plan <файл>`, `--gate-timeout`, `--probes`, `--no-keep-probes`. `--plan` вместе с текстом или `--spec` — код `2`. Файл плана читается в `cmdDo`, ошибка чтения или разбора — код `1`. Ползунок при `--plan`: если флаг ползунка задан явно (`fs.Visit`), берётся он, иначе `Slider` из файла (пустой — `balanced`).

История для промпта: `cmdPlan`/`cmdDo` берут `openJournal().Stats(ctx, repoKey, store.ResolveMinN(cfg.JournalMinN))`. Ошибка — строка `Внимание: журнал не прочитан: <причина>` в `stderr`, история пустая.

Вывод `fibe plan`: при `--json` — `json.NewEncoder(stdout)` с отступом два пробела, только сохранённый план; иначе `planSummary`. Отказ — `fibe plan: <ошибка>` в `stderr`. Коды выхода: `0` — план сохранён; `130` — прерван сигналом; `1` — остальные ошибки, включая сбой записи файла (план при этом печатается). Контекст сигналов — тот же `signalContext`, что у `fibe run`.

Вывод `fibe do`: ошибка до прогона (план) — `fibe do: <ошибка>`, код `1`, а при сигнале — `130`. После прогона — как `cmdRun`: отчёт или сводка, `journalNote`, `writeSelectHint`, `runExitCode`. Перед отчётом в `stderr` печатается строка `План: class=<…> workflow=<…> гейт: <команда> (платных вызовов на план: N)`.

`main`: ветки `plan` и `do` — `os.Exit(cmdPlan(os.Args[2:], os.Stdout, os.Stderr))`, `os.Exit(cmdDo(...))`. Строки справки: `fibe plan [флаги] "<задача>"  — построить и проверить план задачи (платный планировщик)` и `fibe do   [флаги] "<задача>"  — план + прогон роя (или --plan <файл>)`.

### §6. Тестирование

Тесты используют стаб `Executor`. Запрос планировщика узнаётся по `JSONSchema == planner.JSONSchema`, ответы — `StructuredOutput` с JSON плана. Тесты `cmd/fibe` вызывают только пути без исполнителя: ошибки использования и разбор `--plan` с невалидным файлом. Остальное проверяется в `run`.

### §7. Документы

`DECISIONS.md`: запись D-022 (решения 1–7 proposal, §3–§4). Дизайн §5.5: после таблицы — абзац «В v1a MVP (D-022) поддерживается только `best_of_n`; остальные узлы валидатор отвергает».

## Risks / Trade-offs

- **Планировщик без зондов и судьи над собой.** Ошибка плана (не тот пакет) ловится предполётной проверкой: зелёная база в `regression`, синтаксис гейта. Платный вызов плана при этом уже потрачен. Это принято: дешевле, чем отдельный проверяющий вызов.
- **`pkgs` с `...` при большом репозитории** даёт долгий гейт. Срок гейта ограничен `--gate-timeout`.
- **Сохранённый план устаревает** при изменении репозитория. Валидатор при `--plan` перепроверяет пакеты на текущем дереве, а предполётная проверка — RED.
