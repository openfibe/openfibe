# Design

## Context

Мотивация — в proposal.md, раздел «Why». Текущее состояние кода:

- `run.Engine` (`internal/core/run/run.go`) собирается через `NewEngine(exec, prober)`. `RunTask` нормализует `RunSpec`, вызывает `runTask`, а затем, если отчёт создан, эмитит `task_done`. Отчёт создаётся в `runTask` сразу после предполётной проверки (`report := &RunReport{...}`). На ошибках до этого места `runTask` возвращает `nil`-отчёт.
- `SelectTask` (`internal/core/run/select.go`) возвращает непустой отчёт только после того, как дошёл до вызова судьи. Все отказы до судьи возвращают `nil`-отчёт и ошибку.
- `report.json` пишет `saveArtifacts`/`saveSelectArtifacts` из структуры `RunReport`. Поля, добавленные в структуру, `fibe select` переносит в перезаписанный отчёт сам: он разбирает и сериализует ту же структуру.
- `cmd/fibe`: `cmdRun`/`cmdSelect` печатают отчёт (`--json` или сводку) в `stdout`, а подсказки — в `stderr`. Подкоманды выбирает `switch` в `main`.
- `config.Config` уже несёт ключ `gate_timeout_min` и функцию разрешения `run.ResolveGateTimeout`. Ключ `journal_min_n` устроен так же.
- Внешних зависимостей, кроме `gopkg.in/yaml.v3`, нет. `modernc.org/sqlite` v1.62.0 оркестратор добавляет в `go.mod`/`go.sum` в коммите замороженных тестов: модули уже в кэше, а рою не нужна сеть.

## Goals / Non-Goals

**Goals:**
- Каждый прогон после предполётной проверки оставляет одну строку в глобальном журнале. `fibe select` обновляет эту строку.
- `fibe report` показывает честную таблицу по ячейкам `(class, workflow, local_model)` с признаком достаточности данных.
- Журнал никогда не меняет исход прогона.

**Non-Goals:**
- Подмешивание статистики в промпт планировщика, `cost_usd`, `skills`, `entry_mode = do`.
- Импорт старых отчётов, правка и удаление строк журнала.

## Decisions

### §1. Пакет `internal/core/store`

Новый пакет: только стандартная библиотека и `modernc.org/sqlite` (драйвер `"sqlite"` через `database/sql`). Пакет не импортирует `run`, `cmd/fibe` и другие пакеты ядра.

```go
// Classes — закрытый перечень классов задач (дизайн §5.12), в этом порядке.
var Classes = []string{"bugfix", "feature", "refactor", "test", "config_docs", "perf_sec"}

// ErrUnknownClass — класс задачи вне перечня Classes.
var ErrUnknownClass = errors.New("неизвестный класс задачи")

// ValidateClass: "" и значения из Classes — nil; иначе
// fmt.Errorf("%w %q: допустимы %s", ErrUnknownClass, c, strings.Join(Classes, ", ")).
func ValidateClass(c string) error

// SchemaVersion — версия схемы, которую знает эта версия fibe.
const SchemaVersion = 1

// ErrSchemaTooNew — база создана более новой версией fibe.
var ErrSchemaTooNew = errors.New("журнал создан более новой версией fibe")

// DefaultMinN — порог достаточности данных ячейки по умолчанию (дизайн §5.12, §9.6).
const DefaultMinN = 10

// ResolveMinN: n > 0 — n, иначе DefaultMinN.
func ResolveMinN(n int) int

// DefaultPath: непустая FIBE_JOURNAL — она; иначе <home>/.local/share/fibe/journal.db.
func DefaultPath() (string, error)

// RepoKey — абсолютный путь без символических ссылок (filepath.Abs, затем filepath.EvalSymlinks).
func RepoKey(path string) (string, error)

// Entry — строка журнала, одна на прогон (ключ RunID).
type Entry struct {
	RunID              string    `json:"run_id"`
	TaskID             string    `json:"task_id"`
	Repo               string    `json:"repo"`
	Class              string    `json:"class"`
	EntryMode          string    `json:"entry_mode"`
	Slider             string    `json:"slider"`
	Workflow           string    `json:"workflow"`
	LocalModel         string    `json:"local_model"`
	Jobs               int       `json:"jobs"`
	GateMode           string    `json:"gate_mode"`
	CandidatesTotal    int       `json:"candidates_total"`
	CandidatesGreen    int       `json:"candidates_green"`
	UsedTestAuthor     bool      `json:"used_test_author"`
	ProbesTotal        int       `json:"probes_total"`
	ProbesPassed       int       `json:"probes_passed"`
	JudgeVerdict       string    `json:"judge_verdict"`
	JudgeRejectedGreen bool      `json:"judge_rejected_green"`
	UsedRepair         bool      `json:"used_repair"`
	UsedEscalate       bool      `json:"used_escalate"`
	FinalStatus        string    `json:"final_status"`
	LocalInTokens      int       `json:"local_in_tokens"`
	LocalOutTokens     int       `json:"local_out_tokens"`
	PaidCalls          int       `json:"paid_calls"`
	WallSec            float64   `json:"wall_sec"`
	StartedAt          time.Time `json:"started_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// Cell — ячейка статистики (class, workflow, local_model).
type Cell struct {
	Class              string         `json:"class"`
	Workflow           string         `json:"workflow"`
	LocalModel         string         `json:"local_model"`
	N                  int            `json:"n"`
	Statuses           map[string]int `json:"statuses"`
	JudgeRejectedGreen int            `json:"judge_rejected_green"`
	Repairs            int            `json:"repairs"`
	Escalations        int            `json:"escalations"`
	AvgPaidCalls       float64        `json:"avg_paid_calls"`
	AvgWallSec         float64        `json:"avg_wall_sec"`
	Reliable           bool           `json:"reliable"`
}

// Journal — журнал прогонов по пути к файлу базы. Создание Journal не трогает диск:
// база открывается на каждый вызов и закрывается после него.
type Journal struct{ /* path string */ }

func New(path string) *Journal
func (j *Journal) Path() string

// Upsert создаёт базу при необходимости и записывает строку e, заменяя строку
// с тем же RunID; StartedAt существующей строки сохраняется, UpdatedAt ставится
// временем записи (UTC).
func (j *Journal) Upsert(ctx context.Context, e Entry) error

// Entries читает строки репозитория repo ("" — всех) в порядке started_at, run_id.
// Нет файла — (nil, nil) без создания файла.
func (j *Journal) Entries(ctx context.Context, repo string) ([]Entry, error)

// Stats сводит строки репозитория repo ("" — всех) в ячейки; minN — порог Reliable
// (N >= minN). Нет файла или строк — (nil, nil) без создания файла.
func (j *Journal) Stats(ctx context.Context, repo string, minN int) ([]Cell, error)
```

**Открытие на запись (`Upsert`).** Пустой путь — ошибка «путь журнала не задан». `os.MkdirAll(dir, 0o700)`. Если файла нет, он создаётся `os.OpenFile(path, O_RDWR|O_CREATE|O_EXCL, 0o600)` и сразу закрывается (`ErrExist` — не ошибка): так новый файл получает права `0600` до того, как его откроет SQLite. **Существующий файл приложение само не открывает:** закрытие любого дескриптора файла снимает POSIX-блокировки SQLite всего процесса, и параллельная запись другой горутины теряла бы блокировку посреди транзакции (правка по ревью 5c030da). Проверка и создание идут под мьютексом пакета, чтобы собственный дескриптор закрывался до открытия базы другой горутиной. Права существующих каталога и файла не меняются. Затем `sql.Open("sqlite", dsn(path, "_pragma=busy_timeout(5000)&_txlock=immediate"))`, где `dsn` — `"file:" + (&url.URL{Path: path}).EscapedPath() + "?" + параметры`: символы `?`, `#`, `%` в пути не становятся частью URI. Затем `db.SetMaxOpenConns(1)`. `_txlock=immediate` нужен потому, что транзакция `DEFERRED`, которая сначала читает, а потом пишет, при встречной записи получает `SQLITE_BUSY` сразу, минуя `busy_timeout`. Миграция и запись идут в транзакциях `IMMEDIATE`, а версия внутри транзакции миграции перечитывается. **Первым запросом** читается `PRAGMA user_version`. Если номер больше `SchemaVersion`, база закрывается без единой записи, и возвращается `fmt.Errorf("%w: версия схемы %d, эта версия fibe знает %d", ErrSchemaTooNew, v, SchemaVersion)`. Режим журнала SQLite не меняется (WAL не включается): заголовок файла не трогается до проверки версии, и рядом не появляются файлы `-wal`/`-shm`. Если номер меньше `SchemaVersion`, миграции применяются в транзакции. Для версии 0 это `CREATE TABLE IF NOT EXISTS runs (...)` с `run_id TEXT PRIMARY KEY` и индексом по `repo`, затем `PRAGMA user_version = 1`.

**Запись.** `INSERT INTO runs (...) VALUES (...) ON CONFLICT(run_id) DO UPDATE SET <все колонки, кроме run_id и started_at>`. Время хранится текстом фиксированной ширины `2006-01-02T15:04:05.000000000Z07:00` в UTC (строковый порядок совпадает с хронологическим; читается как RFC3339Nano), булевы — `INTEGER` 0/1.

**Открытие на чтение (`Entries`, `Stats`).** Если файла нет (`os.Stat` → `fs.ErrNotExist`), возвращается `(nil, nil)`. Иначе база открывается через DSN `dsn(path, "mode=ro&_pragma=busy_timeout(5000)")` (чтение ждёт эксклюзивную блокировку писателя, а не отказывает сразу), и проверяется версия. Номер больше `SchemaVersion` — та же ошибка `ErrSchemaTooNew`. Номер `0` (пустой файл) — `(nil, nil)`.

**Сводка (`Stats`).** Строки группируются по `(class, workflow, local_model)`. Порядок ячеек: класс по позиции в `Classes`, пустой класс последним, неизвестный (не из перечня) — после пустого; внутри класса — `workflow`, затем `local_model` по возрастанию. `Statuses` содержит только встретившиеся статусы. Средние — арифметические по строкам ячейки. Сводка считается в Go по результату `Entries`: строк немного, а один код проще проверить.

### §2. Класс задачи и поля отчёта в `run`

```go
// RunSpec:
// Class — класс задачи из store.Classes; пусто — класс не указан.
Class string

// RunReport, рядом с TaskID:
RunID     string    `json:"run_id,omitempty"`
StartedAt time.Time `json:"started_at,omitempty"`
TaskClass string    `json:"task_class,omitempty"`
// и рядом с Error:
// JournalError — причина сбоя записи в журнал (в report.json не попадает:
// журнал пишется после последнего сохранения отчёта).
JournalError string `json:"journal_error,omitempty"`
```

- `RunTask` проверяет `store.ValidateClass(spec.Class)` первым делом, до проверок `RepoRoot`/`TaskPrompt`, и возвращает `nil, fmt.Errorf("fibe run: %w", err)`: ни опроса стенда, ни git, ни журнала.
- `runTask` при создании `report` заполняет `RunID: newRunID()` (16 байт `crypto/rand` в hex; при ошибке `crypto/rand` — `fmt.Sprintf("%d", t0.UnixNano())`), `StartedAt: t0.UTC()` и `TaskClass: spec.Class`.
- `time.Time` с `omitempty` в JSON не опускается. Для старых отчётов без поля `started_at` разбор даёт нулевое время, а это допустимо: такие отчёты без `run_id` в журнал не пишутся.

### §3. Запись в журнал из `run`

```go
// Journal — узкий интерфейс журнала прогонов на стороне потребителя.
type Journal interface {
	Upsert(ctx context.Context, e store.Entry) error
}

// WithJournal подключает журнал прогонов; nil — журнал не пишется. Возвращает e.
func (e *Engine) WithJournal(j Journal) *Engine
```

Поле `journal Journal` в `Engine`. `NewEngine` не меняется, поэтому существующие тесты остаются без журнала.

```go
// journalEntry строит строку журнала из отчёта (чистая функция, без ввода-вывода).
func journalEntry(rep *RunReport, repo string) store.Entry

// recordJournal пишет строку отчёта rep в журнал, если журнал подключён и у отчёта
// есть RunID; сбой записывается в rep.JournalError и не возвращается.
func (e *Engine) recordJournal(ctx context.Context, rep *RunReport, repoRoot string)
```

`journalEntry` заполняет поля так:
- `RunID`, `TaskID`, `Class = rep.TaskClass`, `Slider`, `GateMode`, `FinalStatus = string(rep.Status)`, `PaidCalls`, `LocalInTokens`, `LocalOutTokens`, `WallSec = rep.WallSeconds`, `StartedAt` берутся из отчёта; `Repo = repo`; `EntryMode = "run"`; `Workflow = "best_of_n"`.
- `LocalModel`/`Jobs`: если `rep.Stand != nil`, это `Stand.ModelID`/`Stand.OptimalJobs`. Иначе `LocalModel` — `Model` первого кандидата с `Lane == config.LaneFree`, `Jobs = 0`.
- `CandidatesTotal = len(rep.Candidates)`; `CandidatesGreen` — кандидаты с `GatePassed && DQ == ""`.
- `UsedTestAuthor = rep.TestAuthor != nil`.
- `ProbesTotal = len(rep.Probes.FileNames)`. `ProbesPassed` — число файлов `f` из `FileNames`, у которых `Results[f][rep.WinnerIndex] == "pass"`, при `rep.WinnerIndex > 0`. Без `Probes` оба поля `0`.
- `JudgeVerdict = rep.Judge.Verdict` (пусто без судьи); `JudgeRejectedGreen = CandidatesGreen > 0 && (JudgeVerdict == "all_incomplete" || rep.Repair != nil)`; `UsedRepair = rep.Repair != nil`; `UsedEscalate = rep.Escalated`.

`recordJournal`:
1. `e.journal == nil` или `rep.RunID == ""` — выход без записи и без ошибки.
2. `repo, err := store.RepoKey(repoRoot)`. При ошибке — `rep.JournalError = err.Error()`, выход.
3. Контекст записи — `context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)`: запись идёт и после Ctrl-C (`INTERRUPTED`), но не висит дольше 10 с на заблокированной базе.
4. Ошибка `Upsert` → `rep.JournalError = err.Error()`.

Места вызова:
- `RunTask`: сразу после `report, err := e.runTask(...)`, если `report != nil`, до `em.taskDone`. Вызов идёт при любой ошибке, в том числе `ErrSaveArtifacts`.
- `SelectTask`: нынешнее тело переносится в неэкспортируемую `selectTask`, а `SelectTask` вызывает её и при `report != nil` вызывает `e.recordJournal(ctx, report, spec.RepoRoot)`. Отказы до судьи возвращают `nil`-отчёт и журнал не трогают. Исходы после вызова судьи (выбор, повторный `JUDGE_UNAVAILABLE`, прерывание, `NEEDS_HUMAN`) возвращают отчёт и пишут строку.

`JournalError` ставится после последнего сохранения `report.json`, поэтому в файл не попадает. Он виден только в возвращённом отчёте, то есть в выводе `--json`. Так задумано: файл описывает прогон, а не состояние журнала.

### §4. `cmd/fibe`

- `cmdRun`: флаг `--class` («класс задачи: bugfix | feature | refactor | test | config_docs | perf_sec»). Сразу после `fs.Parse` — `store.ValidateClass`, при ошибке `fibe run: <ошибка>` в `stderr` и код `2`. Значение передаётся в `RunSpec.Class`.
- Журнал подключают `cmdRun` и `cmdSelect`: `eng := run.NewEngine(nil, nil).WithJournal(openJournal())`. `openJournal()` возвращает `store.New(path)`. При ошибке `store.DefaultPath()` возвращается `store.New("")`: тогда `Upsert` вернёт ошибку «путь журнала не задан», и она дойдёт до пользователя обычным путём через `JournalError`.
- После печати отчёта (`--json` или сводка) и до подсказки `fibe select` печатается строка `journalNote(rep)`, если она непуста:

```go
// journalNote — предупреждение о сбое записи в журнал ("" — сбоя не было).
func journalNote(rep *run.RunReport) string // "Внимание: запись в журнал не удалась: " + rep.JournalError
```

- Новая подкоманда `report` в `main`: `os.Exit(cmdReport(os.Args[2:], os.Stdout, os.Stderr))`. Строка справки: `fibe report [флаги]           — статистика журнала прогонов по классам задач и моделям`.

```go
// cmdReport реализует fibe report [--repo <путь>] [--all] [--json].
func cmdReport(args []string, stdout, stderr io.Writer) int
```

1. `flag.NewFlagSet("report", flag.ContinueOnError)` с выводом в `stderr`. Ошибка разбора, лишние позиционные аргументы, `--all` вместе с явно заданным `--repo` (проверка через `fs.Visit`) — код `2`.
2. Без `--all`: `repo, err := store.RepoKey(*repoDir)`, при ошибке — `fibe report: <ошибка>`, код `1`.
3. Порог: `store.ResolveMinN(cfg.JournalMinN)`, где `cfg` — `config.Load(globalDir, repoRoot)`. `repoRoot` — путь `--repo` (при `--all` — `.`). Ошибка загрузки конфига — код `1`.
4. `cells, err := store.New(path).Stats(ctx, repo, minN)` (при `--all` — `repo = ""`). Ошибка (в том числе `ErrSchemaTooNew`) — `fibe report: <ошибка>`, код `1`.
5. `--json`: `json.NewEncoder(stdout)` без отступов; пустой список печатается как `[]` и перевод строки. Ничего, кроме JSON, в `stdout` не пишется.
6. Текст: пустой список — `Журнал пуст: <path>`, код `0`. Иначе — таблица `text/tabwriter` с колонками `класс`, `воркфлоу`, `модель`, `N`, `готово`, `без судьи`, `NEEDS_HUMAN`, `ждёт select`, `прервано`, `отбраковка`, `repair`, `эскалация`, `ср. платных`, `ср. время`, `данные`. Статусы печатаются числами, отбраковка/repair/эскалация — `k (p%)` с долей, округлённой до целого (`fmt.Sprintf("%d (%.0f%%)", k, 100*float64(k)/float64(n))`). Средние: `%.1f`; время — в секундах с суффиксом `с`. Пустой класс — `класс не указан`, пустая модель — `—`. В колонке `данные` — `мало данных` при `!Reliable` и пусто иначе. Над таблицей — строка `Журнал: <path>; порог достаточности N >= <minN>`.

### §5. Конфигурация

`config.Config` получает поле `JournalMinN int` (`yaml:"journal_min_n,omitempty" json:"journal_min_n,omitempty"`) рядом с `GateTimeoutMin`. Слияние слоёв такое же, как у `gate_timeout_min`: ненулевое значение репозитория перекрывает глобальное. Отрицательное значение — ошибка загрузки `journal_min_n должен быть неотрицательным: <n>`, как у `gate_timeout_min`.

### §6. Тестирование

Тесты замораживаются до роя (`tasks.md`). Всё идёт на `t.TempDir()`, стабах `Executor` и настоящем SQLite во временном файле, без сети и GPU. В тестах `cmd/fibe` путь журнала задаётся через `t.Setenv("FIBE_JOURNAL", …)`.

### §7. DECISIONS.md

Запись `D-021`: факт — журнал решений из дизайна §5.12 не был реализован, а статистика нужна для открытых вопросов §10 и будущего планировщика. Решение — §1–§5 и решения 1–7 из proposal.

## Risks / Trade-offs

- **Размер бинарника и время первой сборки.** `modernc.org/sqlite` — транслированный в Go SQLite: несколько мегабайт бинарника и около минуты первой компиляции. Это предусмотрено дизайном (§8.1, без cgo). Кэш сборки общий, поэтому гейты кандидатов платят за компиляцию один раз.
- **Конкурентные записи.** Два `fibe run` пишут почти одновременно. `busy_timeout = 5000` плюс срок записи 10 с; при превышении строка теряется с предупреждением (решение 3 proposal).
- **`JournalError` нет в `report.json`.** Узнать о потерянной строке потом можно только по `fibe report`. Это принято: файл описывает прогон.
- **Нулевой `started_at` у строки, созданной `fibe select` по старому отчёту**, невозможен: без `run_id` строка не пишется.
