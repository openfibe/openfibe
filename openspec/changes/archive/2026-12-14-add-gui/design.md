# Design

## Context

Мотивация и выбор подхода — в `proposal.md`. Что есть в коде сейчас:

- `executor.Executor.Run(ctx, ExecRequest) (ExecResult, error)` — одна задача, один итог. Промежуточного вывода нет: `native` ходит в `/v1/messages` без `stream`, `cli` зовёт `claude --output-format json`.
- `native/tools.Set` — готовый набор инструментов с границей рабочей копии, запретом секретов и белым списком `terminal`; команда исполняется без шелла. Набор рассчитан на один последовательный цикл.
- `run.Engine.DoTask` / `SelectTask` — вход `fibe do` и `fibe select`; прогресс — `run.Event` из четырёх видов.
- `gitx` — git с защитой от настроек и хуков пользователя; рабочие копии кандидатов в `.fibe/wt`.
- `store` — журнал в `~/.local/share/fibe/journal.db`, версия схемы проверяется при открытии.

Проверено 2026-12-11:
- стенд отдаёт поток SSE на `/v1/messages` с `"stream": true`, включая `thinking_delta`, `input_json_delta` и `usage` в `message_delta`;
- `claude` 2.1.322: `--tools ""` отключает встроенные инструменты; есть `--mcp-config`, `--strict-mcp-config`, `--output-format stream-json`, `--include-partial-messages`, `--resume`;
- вложенный модуль `…/openfibe/gui` может импортировать `…/openfibe/internal/…`, а `go list ./...` корня его не видит;
- Wails 3.1.0 — стабильный выпуск от 2026-11-01; на macOS и Linux по умолчанию собирается с cgo.

## Goals / Non-Goals

**Goals:**
- Диалог, снимки и запуск роя живут в `internal/core` и проверяются `go test` без окна, GPU и сети.
- `gui/` не содержит правил продукта: только привязка ядра к окну и отрисовка.
- Корневой модуль собирается без cgo и без новых зависимостей окна.

**Non-Goals:**
- Общая замена `executor.Executor` диалоговым интерфейсом: рой остаётся на прежнем контракте.
- Переписывание `native.Executor.Run` поверх нового цикла.

## Decisions

### 1. Раскладка

```
internal/core/chat        сессии, цикл оркестратора, вопросы, разрешения, контекст, запуск роя
internal/core/chat/history  хранилище диалогов sessions.db (§3.1)
internal/core/chat/mcp    локальный MCP-сервер инструментов для claude
internal/core/snapshot    теневой git: снимки, диф, план и исполнение отката
internal/core/native      + поток ответа (общий клиент), + колбэк контекста
gui/                      отдельный модуль: main.go, привязки Wails, frontend/ (TypeScript)
```

`gui/go.mod`: `replace github.com/openfibe/openfibe => ../`. Отдельный модуль, а не `cmd/fibe-gui`: иначе Wails попал бы в `go.mod` CLI, а `go build ./...` гейта потребовал бы cgo и собранный фронтенд.

### 2. Интерфейс ядра для окна

`chat.Service` создаётся через `New(...)` с явными зависимостями (хранилище, снимки, модели, `run.Engine`, часы). Методы возвращают типы, не текст: `Open`, `List`, `Search`, `Send`, `Answer`, `Decide`, `Stop`, `SetModel`, `SetMode`, `SetSlider`, `Compact`, `PreviewRevert`, `Revert`, `Unrevert`, `Fork`, `ConfirmSwarm`, `StopSwarm`, `ApplyResult`, `Delete`.

Наблюдение — `Subscribe(func(Event))`. У события есть `SessionID` и возрастающий `Seq` внутри сессии. Куски потока (`delta`) в базу не пишутся; завершённые блоки пишутся до отправки события. Окно, открывая вкладку, берёт снимок состояния с его `Seq` и применяет только события новее, поэтому перезагрузка страницы не теряет и не дублирует текст.

### 3. Хранение

Новая база `~/.local/share/fibe/sessions.db` (файл 0600, каталог 0700, `FIBE_SESSIONS` переопределяет путь). Не в `journal.db`: у журнала своя версия схемы, и старый `fibe` отказался бы открывать новую.

| Таблица | Содержание |
|---|---|
| `sessions` | id, репозиторий (`store.RepoKey`), название, модель, режим, ползунок, черновик, родитель, времена |
| `turns` | сессия, номер, состояние, причина, времена |
| `messages` | сессия, ход, порядок, роль, блоки JSON как у модели, модель, токены, `reverted_by` |
| `compactions` | сессия, до какого сообщения, содержимое для модели |
| `actions` | сессия, ход, инструмент, снимки до и после, `HEAD`, изменённые пути |
| `pending` | вопрос, решение о команде или карточка роя, ждущие человека |
| `swarm_runs` | сессия, `task_id`, `run_id`, статус, исходная карточка |
| `reverts` | сессия, сообщение, вид, снимок до отката, состояние (`applying`, `done`, `undone`, `sealed`) |
| `agents` | субагенты: ход, поручение, модель, состояние, токены, транскрипт |
| `ui_state` | состояние окна, JSON по ключу (схема 5, задача 4.3): открытые и недавние проекты, вкладки, вид |

Сообщение никогда не удаляется откатом: `reverted_by` убирает его из контекста и ленты. FTS не нужен, пока диалогов сотни: поиск — простое вхождение (§3.1).

### 3.1. Пакет `internal/core/chat/history` (задача 1.2)

Зависит только от стандартной библиотеки и `modernc.org/sqlite`. Схема растёт шагами миграции: версия 1 — таблицы `sessions`, `turns`, `messages`, `pending`, `compactions`; остальные таблицы добавляет следующим шагом та задача, которой они нужны. `turns` (сессия, номер, состояние, причина, времена) отделена от `messages`: прерванный ход может не иметь ни одного ответа.

```go
const SchemaVersion = 2 // 2 — таблица agents (§5.1)
var ErrSchemaTooNew, ErrNotFound, ErrTurnRunning, ErrTurnNotRunning error

func DefaultPath() (string, error)                       // FIBE_SESSIONS или <home>/.local/share/fibe/sessions.db
func Open(ctx context.Context, path string, now func() time.Time) (*Store, error) // now nil — time.Now
func (s *Store) Close() error
func (s *Store) Recover(ctx) (int, error)                // число ходов, ставших прерванными

type Session struct { ID, Repo, Title, Model, Mode, Slider, Draft, ParentID string; CreatedAt, UpdatedAt time.Time }
func (s *Store) CreateSession(ctx, Session) (Session, error)
func (s *Store) Session(ctx, id string) (Session, error)
func (s *Store) Sessions(ctx, repo, query string) ([]Session, error) // repo "" — все, query "" — без поиска
func (s *Store) UpdateSession(ctx, Session) error        // Title, Model, Mode, Slider, Draft
func (s *Store) DeleteSession(ctx, id string) error

type TurnState string // running, done, limit, stopped, failed, interrupted: TurnRunning … TurnInterrupted
type Turn struct { SessionID string; Number int; State TurnState; Reason string; StartedAt, EndedAt time.Time }
func (s *Store) StartTurn(ctx, sessionID string) (Turn, error)
func (s *Store) FinishTurn(ctx, sessionID string, number int, state TurnState, reason string) error
func (s *Store) Turns(ctx, sessionID string) ([]Turn, error)

type Message struct { ID int64; SessionID string; Turn int; Role string; Content json.RawMessage; Model string; InputTokens, CachedTokens, OutputTokens int; CreatedAt time.Time }
func (s *Store) AppendMessage(ctx, Message) (Message, error)
func (s *Store) Messages(ctx, sessionID string) ([]Message, error)

type PendingKind string // question, command, swarm: PendingQuestion, PendingCommand, PendingSwarm
type Pending struct { ID int64; SessionID string; Turn int; Kind PendingKind; Payload json.RawMessage; CreatedAt time.Time }
func (s *Store) AddPending(ctx, Pending) (Pending, error)
func (s *Store) OpenPending(ctx, sessionID string) ([]Pending, error)
func (s *Store) ResolvePending(ctx, id int64, answer json.RawMessage) error

type Compaction struct { ID int64; SessionID string; UpTo int64; Content json.RawMessage; CreatedAt time.Time }
func (s *Store) AddCompaction(ctx, Compaction) (Compaction, error)
func (s *Store) LastCompaction(ctx, sessionID string) (Compaction, bool, error)
func (s *Store) Compactions(ctx, sessionID string) ([]Compaction, error)
```

- **Открытие.** Версия читается первой, до любой записи; более новая — `ErrSchemaTooNew`, файл не меняется побайтно и рядом ничего не появляется. Новый файл — 0600, новый каталог — 0700; права существующих не трогаются. Путь экранируется, как в `store`. Соединение одно, внешние ключи включены, `secure_delete` включён: текст удалённого диалога не остаётся в файле.
- **Название** берётся из первого непустого блока `text` сообщений пользователя: пробелы сжаты, не длиннее 80 знаков, дальше «…». Заданное через `CreateSession` или `UpdateSession` больше не меняется само. Пустое название в `UpdateSession` прежнее не стирает.
- **Порядок списка** — по `UpdatedAt` от новых; его меняют создание, `AppendMessage` и `StartTurn`, но не черновик, модель и название: переключение вкладок не должно переставлять список.
- **Поиск** — вхождение без учёта регистра, в том числе кириллицы, в название или в текст блоков `text`. `LIKE` SQLite не знает регистра кириллицы, поэтому рядом хранится текст в нижнем регистре, а сравнение — `instr`; `%` и `_` — обычные знаки. Рассуждения, входы и выводы инструментов не ищутся.
- **Содержимое** — строка или массив блоков, как в `native.Message`, и возвращается байт в байт. Не строка и не массив — ошибка без записи.
- **Ход.** Второй `StartTurn` при идущем — `ErrTurnRunning`. `FinishTurn` принимает любое состояние, кроме `running`, и в той же транзакции закрывает открытые карточки хода; у не идущего хода — `ErrTurnNotRunning`. Сообщение и карточка неизвестного хода — `ErrNotFound`.
- **`Recover`** вызывается один раз при запуске (экземпляр приложения один). Идущий ход становится `interrupted`, его карточки закрываются. Исключение — ход с открытым вопросом или карточкой роя: он ждёт человека и остаётся идущим; открытый вопрос о команде не продлевает ход, состояние машины могло измениться.
- **`ResolvePending`** второй раз — `ErrNotFound`: ответ из двух окон не записывается дважды.

### 4. Цикл оркестратора

Подробный контракт — §4.3. Ход ведут два пути с одним набором инструментов:

- **local** — свой цикл по образцу `native`: потоковый запрос, блоки `tool_use` по порядку, повторы. Потоковый клиент лежит в `native` и используется только диалогом; запросы кандидатов остаются прежними.
- **claude** — §6.

Инструменты исполняет один `chat.toolRunner` для обеих моделей: `read_file`, `write_file`, `edit_file`, `grep`, `glob`, `terminal` из `native/tools` плюс `ask_user`, `invoke_skill`, `explore`, `start_swarm`. `attempt_completion` в диалоге нет: ход кончается ответом без вызовов.

**Вопрос.** Вход `ask_user`: `questions[1..4]` с полями `question`, `kind` (`single` | `multi` | `text`), `options[{label, description, recommended}]`. Вопрос пишется в `pending` до показа. У локальной модели ответ — обычный `tool_result`, поэтому перезапуск ему не мешает: незакрытый `tool_use` лежит в истории. Отказ — `tool_result` с ошибкой и конец хода.

**Разрешения** (§4.2). `tools.Options` получает `Approve`; `nil` — прежнее поведение, рой не затронут. Команда из белого списка идёт прежним путём без шелла. Остальные после согласия исполняются `sh -c` в корне в окружении пользователя, в своей группе процессов. Композиция (`&&`, `|`) поэтому всегда спрашивает. «Всегда» — набор точных строк в памяти сессии. Вопрос о команде после перезапуска не возобновляется: состояние машины могло измениться.

**Очередность.** Мьютекс на рабочую копию держится от снимка «до» до снимка «после» одного изменяющего инструмента. Откат и отмена берут его же и перепроверяют план под ним. Запрос к модели, вопрос, решение о команде и рой его не держат. Один `tools.Set` на сессию.

**Системный промпт** — английский: роль, правила (спросить при неясности, не угадывать; мелкое делать самому; крупное предложить рою), режим, каталог скиллов, `AGENTS.md` как есть.

### 4.1. Потоковый клиент (задача 1.1)

Файл `internal/core/native/stream.go`; цикл кандидата его не использует.

```go
type Message struct { Role string; Content json.RawMessage }      // json: role, content
type StreamRequest struct { BaseURL, Model, System string; MaxTokens int; Messages []Message; Tools []tools.Spec }
type StreamEventKind string // StreamText "text", StreamThinking "thinking", StreamToolStart "tool_start", StreamRetry "retry"
type StreamEvent struct { Kind StreamEventKind; Index int; Text, ToolID, ToolName string }
type StreamUsage struct { InputTokens, CacheReadInputTokens, CacheCreationInputTokens, OutputTokens int }
type StreamReply struct { Content json.RawMessage; StopReason string; Usage StreamUsage }
type ModelError struct { Status int; Type, Message string }       // Status 0 — ошибка пришла событием потока
type StreamOptions struct { HTTPClient *http.Client; RetryDelays []time.Duration } // нули — как у Options
func NewStreamClient(StreamOptions) *StreamClient
func (c *StreamClient) Send(ctx context.Context, req StreamRequest, onEvent func(StreamEvent)) (StreamReply, error)
```

- `Content` собирается из блоков потока и пригоден для возврата модели как есть: `thinking` с подписью, `text`, `tool_use` с полным `input` (без кусков — `{}`).
- Токены: значения `message_delta` сильнее значений `message_start`, отсутствующие берутся из него.
- Повтор — при сбое транспорта, 5xx, 429, обрыве до `message_stop`, событии `error` вида `overloaded_error` и `api_error`, неразбираемом `input`. Перед повтором — событие `StreamRetry` с причиной в `Text`: наблюдатель отбрасывает показанную часть ответа.
- `stop_reason = max_tokens` посреди `input` или до него: незаконченный `tool_use` в `Content` не попадает, повтора нет.
- Отмена контекста — сразу, без повтора, `errors.Is(err, ctx.Err())`.
- Ответ закончен на `message_stop`, закрытия соединения клиент не ждёт. Неразбираемая строка `data` и кусок неизвестного блока — обрыв с повтором, а не пропуск: иначе текст терялся бы молча. Блок незнакомого вида сохраняется как есть.
- Пустой `partial_json` — не битый вход, а вызов без аргументов. `system` и `tools` без значения в запрос не попадают.
- Незнакомые события и виды кусков пропускаются; длина строки потока не ограничена меньше 64 МиБ.
- Проверено на стенде 2026-12-11: ошибки запроса приходят до потока кодом 400; переполнение окна — `invalid_request_error` с текстом `exceeds the context window`; `input_tokens` не включает `cache_read_input_tokens`; пока модель думает, идут комментарии `: keep-alive`.

### 4.2. Команды с согласия человека (задача 1.3)

```go
type ApprovalRequest struct { Command string; Secrets []string }
type Decision struct { Allow bool; Comment string }
Options.Approve func(ctx context.Context, req ApprovalRequest) (Decision, error)
```

- `nil` — прежнее поведение: те же отказы теми же словами, описание инструмента прежнее. Роя это не касается. `Approve` вместе с `Sandbox` — ошибка `New`: согласие человека относится к его машине.
- Без вопроса идёт ровно то, что и раньше: команда из белого списка, прошедшая все проверки, и `rm` своих файлов. Любой прежний отказ — композиция, кавычки, не из списка, опасный флаг, путь наружу, чужой `rm` — становится вопросом. Исключение — простая команда из белого списка, назвавшая файл секрета (`cat .env`): отказ `is a secret` без вопроса, как требует дельта `native-executor`. Составная или не из списка (`node --env-file=.env app.js`) спрашивает с предупреждением. Отказ `rm` по одному пути по-прежнему ничего не удаляет до вопроса.
- Пустая команда и любой отказ в `ModeReadOnly` (режим `Plan`) — сразу ошибка, без вопроса.
- `Command` — текст модели без изменений. `Secrets` — слова команды, чьё имя файла в перечне секретов, по порядку и без повторов; слова делятся пробелами и знаками шелла, `=`, `:` и запятой (`--env-file=.env` даёт `.env`). Это предупреждение, а не защита: `cat .e*` оно не увидит.
- После согласия — `sh -c <Command>` в корне, в своей группе процессов, без stdin, со сроком набора; срок отсчитывается после решения. Окружение — пользователя плюс `PAGER=cat`, `GIT_PAGER=cat`: запрет сети для `go` и отсечки рабочей копии кандидата сюда не переносятся, иначе согласие на `go get` ничего бы не значило. Вывод и коды — как у прежних команд.
- Команда, чей фоновый процесс держит вывод, не ждёт его: через 3 с (`proc.RunNoLinger`) результат уходит модели с пояснением, оставшиеся в группе процессы снимаются при любом коде команды и при остановке в это окно, ушедшие в свою сессию (`pg_ctl start`) не снимаются, но их дальнейшая запись в закрытый вывод даст `SIGPIPE` (поэтому пояснение советует вывод в файл). У роя и проверок (`proc.Run`) обычный выход прежний; после снятия по сроку или остановке ожидание вывода конечно у всех: раньше такой процесс вешал вызов навсегда.
- `write_file` при `Approve` отказывает для файлов секретов, как `edit_file`: рабочая копия — самого человека. Если нужен `.env.example`, остаётся команда с согласием. У роя запись прежняя.
- Отказ — ошибка инструмента `the user rejected the command` и, если есть, `: <Comment>`. Ошибка `Approve` (отмена хода) — ошибка инструмента, команда не запускается.
- Описание инструмента при `Approve` вне `ModeReadOnly` своё: модель должна знать, что конвейер возможен, но спросит человека.
- Диалог передаёт свой `Allow` без `go mod`: из белого списка он шёл бы без сети, а так спрашивает и работает с сетью. Мьютекс рабочей копии `Approve` отпускает на время ожидания и берёт снова до возврата.

### 4.3. `chat.Service` (задачи 1.4–1.6)

```go
const ( ModeBuild = "build"; ModePlan = "plan" )

type Options struct {
	Store          *history.Store
	Config         func(repo string) (*config.Config, error) // читается перед каждым ходом
	Client         *native.StreamClient
	MaxSteps       int           // 0 — 200 ответов модели на ход
	CommandTimeout time.Duration // 0 — 10 минут
}
func New(ctx context.Context, opts Options) (*Service, error) // вызывает Store.Recover
func (s *Service) Close() error
func (s *Service) Subscribe(fn func(Event)) (cancel func())

func (s *Service) Create(ctx, repo string) (history.Session, error)
func (s *Service) List(ctx, repo, query string) ([]history.Session, error)
func (s *Service) Open(ctx, id string) (State, error)
func (s *Service) SetTitle|SetModel|SetMode|SetSlider|SetDraft(ctx, id, value string) error
func (s *Service) Send(ctx, id, text string) error
func (s *Service) Unqueue(ctx, id string, queued int64) error
func (s *Service) Stop(ctx, id string) error
func (s *Service) Decide(ctx, id string, card int64, d Decision) error
func (s *Service) Answer(ctx, id string, card int64, answers []Answer) error
func (s *Service) Reject(ctx, id string, card int64) error
func (s *Service) Delete(ctx, id string) error

type Decision struct { Allow, Always bool; Comment string }
type Queued struct { ID int64; Text string }
type CommandCard struct { ToolUseID, Command string; Secrets []string }
type QuestionCard struct { ToolUseID string; Questions []Question }
type Question struct { Question, Kind string; Options []Option } // single, multi, text
type Option struct { Label, Description string; Recommended bool }
type Answer struct { Selected []int; Text string }

type State struct { Session history.Session; Turns []history.Turn; Messages []history.Message
	Pending []history.Pending; Queue []Queued; Partial []native.StreamEvent; Seq uint64 }
type EventKind string // session, turn, message, delta, pending, resolved, queue, deleted
type Event struct { SessionID string; Seq uint64; Kind EventKind; Session *history.Session; Turn *history.Turn
	Message *history.Message; Delta *native.StreamEvent; Pending *history.Pending; Resolved int64; Queue []Queued }
```

**Состояние хода — это история.** Каждый результат инструмента пишется своим сообщением `user` сразу после исполнения. Цикл каждый раз смотрит в последний ответ модели: есть вызовы без результата — исполняет их по порядку; нет — спрашивает модель; последним стоит ответ без вызовов — ход закончен. Поэтому продолжение после ответа человека и после перезапуска — тот же цикл, а не отдельная ветка. Число шагов считается по ответам этого хода.

**Запрос к модели** собирается из истории: соседние сообщения одной роли сливаются, внутри `user` сначала `tool_result`, потом текст. Вызову, оставшемуся без результата в законченном ходе, подставляется `tool_result` с ошибкой «прервано» — в базу он не пишется. Рассуждения другой модели не отправляются; ставшее пустым сообщение пропускается. Инструменты — `tools.Set` без `attempt_completion` плюс `ask_user`.

**Очередь.** `Send` при идущем ходе ставит сообщение в очередь, иначе начинает ход. Очередь уходит одним ходом, каждое сообщение — отдельной записью, после `done` и `limit`. После `stopped` и `failed` она ждёт, и сжатие (`Compact`) её тоже не отправляет: следующий `Send` добавит своё сообщение в конец и отправит всё. Живёт в памяти. Ошибка конфигурации или модели — ошибка `Send` до любой записи.

**Остановка** отменяет запрос или команду, дописывает полученную часть текста ответа и заканчивает ход `stopped`; возвращается, когда ход закончен. Не идущий ход — не ошибка.

**Команды.** `Approve` (§4.2) пишет карточку `command`, отпускает рабочую копию и ждёт `Decide`. `Always` запоминает точный текст в памяти сервиса, по диалогу. Белый список — `tools.AllowList(ModeImplement)` без `go mod`.

**Вопросы.** `ask_user` проверяется: 1–4 вопроса с непустым текстом, известный вид; у `single` и `multi` не меньше двух вариантов с непустыми разными названиями и не больше одного рекомендуемого; у `text` вариантов нет. Негодный вход — ошибка инструмента для модели, карточки нет. Годный — карточка `question`, и цикл кончается, а ход остаётся `running`. `Answer` требует ответа на каждый вопрос (`single` — ровно один вариант или текст; `multi` — хотя бы вариант или текст; `text` — текст), пишет `tool_result` `{"answers":[{"question","selected":[названия],"text"}]}` и запускает цикл. Негодный ответ — ошибка, карточка остаётся. `Reject` пишет `tool_result` с ошибкой `the user declined to answer` и заканчивает ход `stopped`.

**Режим и модель** берутся в начале хода и при продолжении. `Plan` — набор `ModeReadOnly`, отказ без вопроса. Наборов два на диалог, чтобы «свои» файлы для `rm` не забывались при смене режима.

**Рабочая копия.** `write_file`, `edit_file` и `terminal` берут замок проекта (ключ — `store.RepoKey`); ожидание замка прерывается остановкой. Чтение, поиск, запрос к модели и ожидание человека его не держат.

**События** рассылаются под замком диалога, в порядке `Seq`, после записи в базу; `Open` берёт тот же замок, поэтому снимок и его `Seq` согласованы. Подписчик не должен звать сервис из обработчика. `Partial` — накопленные части ещё не законченного ответа, по блокам.

**Модель стенда.** Профиль `local_stand` без `model` (так устроен `examples/` и конфиг владельца) получает активную модель из `GET /v1/models`, как у `fibe run`: в начале хода, а у субагентов — при поручении. Стенд не ответил — ошибка `Send` до любой записи.

**`Close`** прерывает ходы и ничего не дописывает: прерванными их сделает `Recover`, а ждущие ответа останутся ждать. После него методы возвращают `ErrClosed`.

Модель Claude встанет сюда на этапе 6: цикл ведёт `claude`, инструменты, карточки и замок — те же.

### 4.4. Файлы, скиллы, инструкции, доверие (задача 1.8)

```go
Options.SkillRoots func(repo string) []skills.Root // nil — скиллы не ищутся
Event{Kind: EventNotice, Notice: string}           // предупреждение, в базу не пишется
```

- **Доверие.** При чтении модели, до любого обращения к сети (и к `GET /v1/models`), — `run.CheckRepoTrust`: та же проверка, что у песочницы. Отказ — ошибка `Send`, `Answer` и `Compact`; сам диалог открывается и читается.
- **Упоминание** — `@путь` или `@"путь с пробелами"` в начале сообщения либо после пробела, скобки или кавычки; знаки препинания в конце не в счёт. Если внутри рабочей копии есть такой файл, к сообщению добавляется блок `text` `<file path="…">…</file>` с тем, что вернул бы `read_file` (те же границы, секреты и предел вывода). Каталог, несуществующий путь и путь наружу остаются просто текстом. Файл, который `read_file` читать отказывается (секрет, двоичный), — ошибка `Send` с его причиной: сообщение не отправлено и не встало в очередь. Повтор одного файла не дублируется.
- Файлы читаются, когда сообщение уходит модели, а не когда встаёт в очередь.
- **Скиллы.** `/имя` первым словом — явный выбор, если такой скилл есть; иначе это просто текст. Срабатывание по триггерам, запрет шелл-вставок и предел блока — `skills.Prepare`, как у `fibe run`. Скилл, уже внедрённый в этот диалог, по триггеру второй раз не внедряется. Блок скиллов — отдельный блок `text` сообщения. Предупреждения `Prepare` — `EventNotice`. Каталог найденных скиллов — в системном промпте, загрузка — `invoke_skill`, в обоих режимах.
- **`AGENTS.md`** из корня рабочей копии — в системном промпте, до 64 КиБ, дальше пометка об обрезке; ссылка наружу не читается.
- Название диалога берётся из первого непустого блока `text` — из слов пользователя, а не из вложения.

### 5. Контекст и сжатие

```go
type ContextUse struct { Used, Window, Threshold int; Compacting bool } // 0 — неизвестно
func (u ContextUse) Percent() (int, bool)              // доля вниз до целого; false — окно или занятое неизвестны
func (s *Service) Compact(ctx, id string) error
State.Context ContextUse; State.Compactions []history.Compaction; Event{Kind: EventContext, Context: *ContextUse}; Event{Kind: EventCompaction, Compaction: *history.Compaction}
```

**Занято** — вход последнего ответа текущей модели вместе с кэшем плюс его выход. Ответ засчитывается, если он дан после последнего сжатия и его модель — выбранная сейчас; иначе неизвестно. Оценки по длине текста окну не показываются.

**Окно** — `context_window` профиля → `meta.n_ctx` из `GET /v1/models` (срок 3 с, удачный ответ запоминается по адресу и модели) → неизвестно. Профиль сильнее: у стенда владельца сервер сообщает 1 048 576, а рабочее окно задано в 600 000. Порог — 70 % окна; при неизвестном окне автоматического сжатия по порогу нет.

**Сжатие** не трогает сообщения: в `compactions` пишется содержимое для модели и последнее учтённое сообщение. Запрос = последнее сжатие + сообщения после него. Поэтому откат за отметку сжатия просто берёт предыдущую.

1. *Первая ступень* — `condenseHistory` из `native` (экспортируется как `CondenseMessages`): режет старые выводы инструментов, длинные входы и рассуждения, последние 6 сообщений не трогает.
2. *Вторая ступень* — сводка той же моделью, без инструментов. Хвост — последние 6 сообщений, сдвинутые вперёд до первого ответа модели, чтобы результат не остался без своего вызова. Всё до хвоста заменяется одним сообщением `user`: сводка и дословно последнее сообщение пользователя, если оно не в хвосте. Задача пользователя поэтому не зависит от качества сводки.

**Когда.** Перед каждым запросом хода: занято больше порога → первая ступень; если оценка после неё (занято × доля оставшихся байт) выше 60 % окна → вторая. Отказ сервера по длине → обе ступени один раз на запрос и повтор; второй отказ или сбой сводки кончает ход `failed` с этой причиной. `Compact` — между ходами, сразу обе ступени; при идущем ходе — ошибка. Пока он работает, `Send` ставит сообщение в очередь, а `Stop` его прерывает. Если сокращать нечего, `Compact` возвращает `ErrNothingToCompact`.

Отказом по длине считается `ModelError`, в тексте которого есть `context window`, `context length`, `context size` или `prompt is too long`.

`claude` сжимает свою сессию сам, внутри хода (§6).

### 5.1. Субагенты и ход агентов

`ExecRequest.OnProgress func(AgentProgress)`, `nil` — ничего; вызывает только `native`: при начале инструмента (имя и цель) и после ответа модели (токены, окно, сжатия). `swarm` и `testauthor` превращают его в `run.Event` вида `agent_progress`. `formatEvent` для него возвращает пустую строку, `printEventProgress` пустое не печатает. Исполнителя `cli` не трогаем: его `--output-format json` отдаёт только итог.

```go
// executor
type AgentProgress struct { Tool, Target string // начало инструмента; пустой Tool — пришёл ответ модели
	ContextUsed, Window, InputTokens, OutputTokens, Condensations int }
ExecRequest.OnProgress func(AgentProgress)

// history, шаг схемы 2
type Agent struct { ID int64; SessionID string; Turn int; Role, Title, Prompt, Model string; State TurnState; Result string
	ContextUsed, Window, InputTokens, OutputTokens int; StartedAt, EndedAt time.Time }
func (s *Store) AddAgent(ctx, Agent) (Agent, error)                      // State — running
func (s *Store) FinishAgent(ctx, a Agent, transcript json.RawMessage) (Agent, error)
func (s *Store) Agents(ctx, sessionID string) ([]Agent, error)
func (s *Store) AgentTranscript(ctx, sessionID string, id int64) (json.RawMessage, error)

// chat
type AgentState struct { ID int64 // 0 — оркестратор
	Turn int; Role, Title, Model string; Paid bool; State, Action, Result string // State: idle, running, waiting или состояние хода
	Context ContextUse; InputTokens, OutputTokens int; StartedAt, EndedAt time.Time }
Options.Explorer executor.Executor // nil — native.New
State.Agents []AgentState          // первый — оркестратор, дальше субагенты по порядку
Event{Kind: EventAgent, Agent: *AgentState}
func (s *Service) AgentTranscript(ctx, id string, agent int64) (json.RawMessage, error)
```

**`explore {tasks[1..3]: {title, prompt}}`** запускает `native.Executor` в `ModeReadOnly` на `default_local` со сроком 10 минут на поручение. Одновременно идёт не больше `optimal_jobs` субагентов на все диалоги (не задано — 3). Если `default_local` идёт через исполнитель `cli`, субагенты всё равно берут `native`: им нужен только адрес стенда. Замок рабочей копии им не нужен. Инструмент есть в обоих режимах; если `default_local` не `local_stand` с адресом, его нет в списке.

**Платный оркестратор (6.5)** получает в системном промпте раздел о цене чтения: его чтение платное, субагенты бесплатны; больше пары файлов или команд — поручить `explore`, самому читать файл перед правкой или ради точного текста. Раздел есть, только если профиль `lane: paid` и `explore` в списке. Живой ход 2026-12-13 без раздела: Sonnet сам выполнил `ls`, `git log` и `head`, хотя `explore` был. Живой ход с разделом (Opus, копия семи пакетов OpenFibe, «разберись в проекте»): один вызов `explore`, стенд прочитал 205 тыс. токенов бесплатно, Opus потратил 8,9 тыс. входа и 1 тыс. выхода, ход — 24 с.

Результат инструмента — по разделу `## <title>` на поручение, в порядке поручений: ответ субагента либо `failed: <причина>`. Ошибкой он становится, только если сорвались все. Негодный вход — ошибка инструмента. Стенд не назвал модель — ошибка инструмента с причиной, записей нет. Остановка хода отменяет субагентов, их записи становятся `stopped`; `Recover` делает оборванных `interrupted`.

**Оркестратор** в `State.Agents` живёт в памяти диалога: состояние, текущее действие (инструмент и его цель — путь, шаблон или команда; при запросе к модели пусто), заполнение контекста, сумма токенов диалога по выбранной модели. `waiting` — открыт вопрос или карточка команды. Событие `EventAgent` — на каждое изменение; из-за частей ответа оно не рассылается.

Агенты прогонов роя добавляются к этому списку в задаче 3.4 из `run.Event`.

**Сделано (3.1).** `run.EventAgentProgress` с полями `Role` (`test_author`, `candidate`, `repair`, `escalate`) и `Progress`; `swarm.BestOfNOptions.OnProgress(index, lens, p)` — у `repair` и эскалации свой обработчик через копию `Base`; `testauthor.Options.OnProgress`. `printEventProgressTo` пустую строку `formatEvent` не печатает.

### 6. Claude

`claude -p --model <m> --tools "" --mcp-config <файл 0600> --strict-mcp-config --setting-sources "" --allowedTools "mcp__fibe__*" --system-prompt … --output-format stream-json --include-partial-messages --verbose`, продолжение — `--resume <id>`.

Инструменты отдаёт MCP-сервер внутри приложения: `127.0.0.1`, случайный порт, случайный токен на ход в заголовке; адрес и токен — в файле, не в аргументах (аргументы видны в `ps`). Сервер знает, какой сессии принадлежит токен, и умирает вместе с ходом.

Альтернатива — встроенные инструменты `claude` с `--permission-prompt-tool`. Отклонена: снимки до и после, запрет секретов и очередность пришлось бы повторять хуками, а команды терминала шли бы мимо отката.

Учётных данных подписки `fibe` не касается: запускается неизменённый `claude` пользователя.

**Откат, ответвление и смена модели.** Сессия `claude` не правится. Если её содержание разошлось с диалогом, начинается новая: первое сообщение содержит прежние ходы текстом (с теми же правилами сжатия), затем новое. Вопрос, переживший перезапуск, продолжается так же.

### 6.1. Живая проверка (задача 6.1, `claude` 2.1.322, 2026-12-12)

Пять коротких ходов Sonnet с поддельным MCP-сервером на Python. Расхождения с тем, что было написано выше, и что из них следует:

- **Срок вызова.** Вызов MCP-инструмента `claude` обрывает через ~60 с, а при `MCP_TOOL_TIMEOUT` — через 300 с тишины: «sent no response or progress for 300s». Прогресс шлёт сервер, а не `claude`, и пустой поток прогресса сервер `fibe` слать не умеет (ответ — один JSON). Снимает оба предела поле `timeout` (мс) у сервера в файле `--mcp-config`: ответ через 665 с дошёл. Поэтому файл задаёт `timeout` в 7 суток, а `MCP_TOOL_TIMEOUT` — то же значение. Вопрос ждёт внутри вызова, процесс `claude` живёт, пока ждёт человек.
- **Связь вызова с ответом модели.** В `tools/call` приходит `_meta."claudecode/toolUseId"` — id блока `tool_use` из потока. По нему вызов находит своё сообщение в истории: действие и снимок привязаны к нему, как у локальной модели.
- **Порядок потока.** `system/init` → `stream_event` (части ответа) → событие `assistant` с готовым ответом (id `msg_…`, блоки, usage) — раньше `message_stop` и раньше вызова MCP → результаты вызовов событием `user` → `result` с `modelUsage[модель].contextWindow`. Ответ API приходит одним или несколькими событиями `assistant` с одним id; они склеиваются. Имена инструментов — с приставкой `mcp__fibe__`, у блока есть служебное поле `caller`; в историю идёт голое имя без `caller`, как у локальной модели.
- **Окружение.** При `--setting-sources ""` у `claude` только инструменты `mcp__fibe__*`: `CLAUDE.md`, `AGENTS.md`, память и хуки пользователя не читаются. `--bare` не годится: без него не читается OAuth подписки. Клиент сначала шлёт `server/discover`, затем `initialize`; `GET /mcp` получает 405, незнакомый метод — ошибку JSON-RPC.
- **Сессия.** `--session-id <uuid>` задаёт id новой сессии заранее, `--resume` с новым портом и токеном продолжает прежнюю. Системный промпт `claude` записывает один раз (`--system-prompt-snapshot` включён по умолчанию): при продолжении новый промпт не действует.

### 6.2. Ход с Claude (задачи 6.2–6.3)

**MCP-сервер** (`internal/core/mcpserve`): `127.0.0.1:0`, путь `/mcp`, токен — 32 случайных байта в заголовке `Authorization: Bearer`. Файл настройки — во временном каталоге хода, права 0600. Запрос без токена или с чужим — 401, с заголовком `Origin` — 403. Сервер закрывается вместе с запуском `claude`, и вызовы, которые ещё идут, прерываются.

**Связь с сессией** хранится в `claude_links` (схема 6): id сессии `claude`, профиль, отпечаток системного промпта, последнее сообщение диалога, которое сессия знает, и последний откат, убравший сообщения до её начала. Ответвление связь не копирует.

**Продолжить или начать заново.** Сессия продолжается (`--resume`), только если выполнены все условия:
- профиль и отпечаток промпта те же;
- ход с последним известным ей сообщением кончился `done`: сбой, остановка, предел шагов или падение приложения (`interrupted`) могли оборвать сессию посреди вызова;
- ни одно известное ей сообщение не убрано откатом, сделанным после её начала. Номера откатов растут, поэтому откат старше отметки в связи сессии не мешает: пересказ убранного уже не содержал;
- после известного места в диалоге только новые сообщения человека. Они и уходят первым сообщением.

Иначе начинается новая сессия с `--session-id`. Её первое сообщение — пересказ прежнего диалога (`transcript` с действующими сжатиями, не длиннее 400 000 знаков с конца), затем новые сообщения человека или «Continue the work from this point.». Если `--resume` не дал `init` (сессию удалили), тот же ход один раз начинает новую сессию. Любой итог запуска, кроме успеха, связь снимает.

**Вызов инструмента** исполняет тот же `exec`, что у локальной модели: режим, подтверждение, запрет секретов, снимки и замок рабочей копии общие. Вызовы идут по одному. Вызов ждёт, пока его `tool_use` будет записан в историю. Обычно это `message_stop`, а не позже чем через 3 с — тогда записывается собранное. Результат пишется в историю до ответа `claude`.

**Вопрос и рой** ждут внутри вызова. До показа карточки диалог запоминает ждущий вызов (`dialog.wait`). Ответ, решение о рое и отказ отдаются ему, а не новому циклу. Цикл при этом не завершается, поэтому `Answer` и `lockRun` его не ждут. Исправная текущая модель для этого не нужна: ход продолжает сам вызов, даже если человек тем временем выбрал недоступную модель. Отказ отвечать отдаёт результат и снимает процесс, ход кончается `stopped`. Если `claude` бросил вызов или приложение закрыли, карточка остаётся открытой. Ответ на неё продолжает ход новой сессией по общему правилу: последнее сообщение — результат, а не текст человека. Карточка команды так не живёт: решение по ней ждёт только живой вызов. Если `claude` умер, не дождавшись решения, ход кончается сбоем и карточка закрывается.

**Поток.** Части текста и размышлений и начало вызова уходят в ленту, как у локальной модели. Ответ модели записывается с usage: вход вместе с созданием кэша, кэш, выход из `message_delta`. Ответ API, записанный по частям (вызов пришёл раньше его конца), несёт вход и шаг в первой части; у следующих — только прирост выхода. Результаты, которые `claude` получил не от `fibe` (свой обрыв по сроку), тоже пишутся в историю. После остановки допечатанное процессом не записывается, остаётся начатый текст, как у локальной модели.

**Окно** — `context_window` профиля, иначе `contextWindow` из `result` последнего запуска (запоминается до закрытия приложения).

**Конец хода.** Остановка — `stopped`. Нет `result` — `failed` с хвостом stderr. `result.is_error` — `failed` с его текстом. Предел шагов считает ответы модели хода с вызовами: на пределе процесс снимается, ход — `limit`.

**Программа** — `program` профиля `cli_template`, иначе `Options.Claude`, иначе `claude` из `PATH`. Нет программы — профиль недоступен с причиной «claude is not installed or not on PATH», а ход не начинается. Стенд и его активная модель для Claude не нужны.

**Сжатие.** Свою сессию `claude` сжимает сам. Пороги `fibe` к нему не применяются, а окно и заполнение показываются по его учёту. Сжатия диалога действуют только на пересказ для новой сессии.

### 6.3. Учёт платных ходов (задача 6.4)

```go
type Usage struct { PaidTurns int; Models []ModelUsage }       // State.Usage, Event{Kind: EventUsage, Usage: *Usage}
type ModelUsage struct { Model string; Paid bool; Turns, InputTokens, OutputTokens int }
```

**Что хранится (схема 6).**
- Ход помнит профиль и платность, с которыми он начался: `turns.model`, `turns.paid`. Смена профиля и его `lane` прежний счёт не меняет.
- Сжатие помнит модель, которая делала сводку, её токены и было ли сжатие по кнопке: `compactions.model`, `paid`, `manual`, `input_tokens`, `output_tokens`.
- Ответвление переносит ходы вместе с моделью и платностью.

**Счёт.**
- Платные ходы — это платные ходы и платные сжатия по кнопке.
- Токены считаются по моделям: ответы оркестратора, сводки и субагенты. Вход считается вместе с кэшем.
- Убранное откатом остаётся в счёте: оно уже оплачено.
- Счёт рассылается при начале хода, после каждого ответа модели, после сжатия и после конца субагента. Окно показывает его в подробностях индикатора контекста. Под «Compact now» у платной модели есть пометка, что сжатие — платный ход.

**Сжатие в диалоге с Claude.** Сводку делает `claude -p --tools "" --strict-mcp-config --setting-sources "" --output-format json` без MCP-сервера, а её токены берутся из `usage` итога. Связь с сессией после сжатия снимается. Следующий ход начинает новую сессию с пересказом, который начинается со сводки. Внутри хода `fibe` Claude не сжимает: это делает сам `claude`.

**Известные пределы счёта.** Сводка, которая не сократила запрос или вернула ошибку, не записывается вместе со своими токенами: таких сжатий нет и в истории. Счёт и рассылка перечитывают историю диалога на каждый ответ модели: для сотен сообщений это миллисекунды SQLite. Сбой такого чтения пропускает рассылку, а не ход: `Open` пересчитает.

**Платный ход начинается только действием человека.** Итог роя в диалоге с платной моделью ход не ставит (§8.1). Профиль, который запускает `claude`, с `lane: free` конфиг не принимает.

**Живая проверка 6.4** (`claude` 2.1.322, Sonnet, временный репозиторий и база):
- Вопрос ждал ответа 20 с внутри вызова. Ответ «teal» вписан в `notes.txt` правкой файла.
- Команда `touch` прошла через карточку и решение человека.
- Откат первого хода целиком вернул `notes.txt`. Следующий ход начал новую сессию и не знает убранного ответа.
- Счёт: 3 платных хода, окно 1 000 000 из `claude`.
- Заголовок `Origin` `claude` не шлёт: сервер, отказывающий таким запросам, работал.

### 7. Снимки

Теневой репозиторий на проект: `~/.local/share/fibe/snapshots/<sha256 RepoKey>.git`. Снимок — дерево: `git --git-dir=<теневой> --work-tree=<проект>` со своим индексом, `add -A`, `write-tree`, ссылка `refs/fibe/<session>/<n>`. Индекс теневого репозитория сохраняется между снимками, поэтому повторный снимок читает только изменившееся.

- **Побайтно:** в `info/attributes` теневого — `* -text -eol -ident -filter -working-tree-encoding`; `core.autocrlf=false`, `core.fileMode=true`, `core.symlinks=true`. `info/attributes` сильнее `.gitattributes` проекта.
- **Игнорирование:** `.gitignore` проекта действует сам; `info/exclude` проекта и глобальный `core.excludesFile` копируются в теневой перед снимком. `.git` и `.fibe` исключаются всегда. Путь, который пишет инструмент правки, добавляется `add -f`.
- **Без `alternates`** на объекты пользователя: его `git gc` сломал бы снимки. Цена — одна копия дерева при первом снимке.
- Окружение — как у `gitx`: без хуков, без настроек пользователя, без `GIT_DIR` извне.

**План отката** для пути `p` — чистая функция от действий диалога и текущего состояния (действия других диалогов видны в снимках, отдельно не нужны):
- цель = `p` в снимке «до» первого действия сессии после выбранного места, изменившего `p`;
- `p` чист, если текущее содержимое равно снимку «после» последнего такого действия и между соседними действиями сессии «до» следующего равно «после» предыдущего;
- иначе — «изменён не только этим диалогом».

Исполнение: снимок текущего состояния → запись `reverts(applying)` → файлы через временный файл и `rename` → `done`. Отмена — тот же план в обратную сторону. `applying`, найденный при запуске, показывается пользователю с перечнем.

Уборка при запуске: диалоги без изменений 30 дней теряют ссылки снимков, затем `git gc --prune=now` в теневом репозитории (подробно — §7.2 «Срок хранения»).

### 7.1. Пакет `internal/core/snapshot` (задачи 2.1–2.3)

Зависит от `gitx` и стандартной библиотеки, о диалогах не знает: шаги и ссылки ему передаёт `chat`.

```go
const MaxNewFile = 10 << 20
func DefaultRoot() (string, error) // FIBE_SNAPSHOTS или <home>/.local/share/fibe/snapshots

type Repo struct{ … }               // один на проект в процессе; методы можно звать параллельно
func Open(ctx context.Context, root, project string) (*Repo, error)

type Snapshot struct { Tree string; Skipped, Nested []string }
func (r *Repo) Take(ctx, keep string, force []string) (Snapshot, error)

type Entry struct { Mode, Blob string }  // Mode "" — пути нет; 100644, 100755, 120000
type Change struct { Path string; Old, New Entry }
func (r *Repo) Changes(ctx, from, to string) ([]Change, error)
func (r *Repo) Entries(ctx, tree string, paths []string) (map[string]Entry, error)
func (r *Repo) Patch(ctx, from, to string, paths []string) (string, error)
func (r *Repo) Compose(ctx, base string, entries map[string]Entry) (string, error)
func (r *Repo) Has(ctx, tree string) (bool, error)

type Step struct { Changes []Change; AfterMissing bool }
type PathState string // clean, changed_after, changed_between, unknown
type PathPlan struct { Path string; Target, Current Entry; State PathState }
func Plan(steps []Step, current map[string]Entry) []PathPlan

type Write struct { Path string; Entry Entry }
type WriteResult struct { Path string; Err error }
func (r *Repo) Apply(ctx, writes []Write) []WriteResult

func Existing(root, project string) (*Repo, bool, error) // есть ли теневой; проекта может не быть
func (r *Repo) Forget(ctx, prefix string) (int, error)   // убрать ссылки refs/fibe/<имя>/…
func (r *Repo) Prune(ctx) error                          // git gc --prune=now под мьютексом Repo
```

- **`Open`.** Теневой репозиторий — `<root>/<sha256 RepoKey>.git`, голый, каталоги 0700; создаётся при первом вызове. В его `config`: `core.autocrlf=false`, `core.fileMode=true`, `core.symlinks=true`, `core.hooksPath=/dev/null`, `gc.auto=0`; `core.ignoreCase` и `core.precomposeUnicode` git выставляет сам при создании. `info/attributes` — строка из §7.
- **Окружение git.** Все `GIT_*` пользователя отбрасываются; задаются `GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE` теневого, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1`. Вызов идёт через `gitx.Run` из корня проекта. Проект в подкаталоге репозитория пользователя (`rev-parse --show-prefix` не пуст): правила выше проекта теневой git не видит, а шаблоны `info/exclude` привязаны к корню репозитория, поэтому правила не копируются, а `info/exclude` теневого получает сами неотслеживаемые игнорируемые пути (`ls-files -o -i --exclude-standard --directory`), экранированные и привязанные к корню проекта; путь с переводом строки шаблоном не записать — он входит в снимок. Репозиторий пользователя только читается: `rev-parse --git-path info/exclude`, `config --path core.excludesFile` (не задан — `$XDG_CONFIG_HOME/git/ignore` или `~/.config/git/ignore`), `ls-files` для больших файлов. Проект не репозиторий — правил пользователя нет, снимки работают.
- **`Take`.** Под мьютексом `Repo`: `info/exclude` теневого = `/.fibe` + файлы правил пользователя; `ls-files -o --exclude-standard -z` даёт новые для теневого индекса пути. Путь с `/` на конце — вложенный репозиторий: в `Nested` и исключается. Обычный файл больше `MaxNewFile`, не отслеживаемый пользователем и не названный в `force`, — в `Skipped` и исключается. Затем `add -A` с исключениями `:(exclude,literal)` через `--pathspec-from-file`, `add -f` для существующих путей из `force` (`.git`, `.fibe`, выход за корень — ошибка без снимка), `write-tree`; непустой `keep` (только `refs/fibe/…`) — ссылка `<keep>/<дерево>`. `Skipped` и `Nested` — в порядке путей, как их отдаёт git.
- **`Changes`** — `diff-tree -r -z --no-renames --raw`, по путям. Подмодули в снимок не попадают, поэтому изменений `160000` не бывает.
- **`Entries`** — записи путей в дереве; отсутствующий путь — `Entry{}` в ответе. **`Has`** — дерево на месте (`rev-parse --verify`): `gc` убирает недостижимое целиком, блобы отдельно проверять не нужно.
- **`Patch`** — `diff-tree -p --no-renames`, только по `paths`; двоичный файл git называет строкой `Binary files … differ`.
- **`Compose`** — дерево `base` с заменёнными записями (`Entry{}` — путь убран), через временный индекс; для дифа окна от текущего снимка к целям отката.
- **`Plan`** — чистая функция, §7 «План отката». Шаги — действия диалога после выбранного места по порядку. Для пути `p`: цель — `Old` первого шага, менявшего `p`; `clean` — текущая запись равна `New` последнего такого шага и между соседними такими шагами `New` предыдущего равно `Old` следующего; иначе `changed_after` (расходится текущая) или `changed_between`. Шаг с `AfterMissing` — его `Changes` вызывающий берёт до следующего снимка, все его пути получают `unknown`. Путь, у которого цель совпала с текущей записью, в план не попадает. Порядок — по пути.
- **`Apply`** пишет записи в рабочую копию: сначала удаления (на месте удалённого каталога может встать файл), затем запись — во временный файл в том же каталоге и `rename`; режим 100755 даёт исполняемый файл, 120000 — ссылку. Права файла на месте сохраняются (0600 остаётся 0600), исполняемость — из снимка; файла не было — 0644 или 0755. Каталог, опустевший после удаления, удаляется вверх до корня. Путь, чей родитель — символическая ссылка, — ошибка этого пути: запись не уходит за корень. Ошибка одного пути не останавливает остальные; путь вне корня, в `.git` или `.fibe` — ошибка этого пути без записи.
- **Отмена отката** — тот же `Plan` по одному шагу: от снимка перед откатом к снимку после него.

### 7.2. Действия и откат в `chat` (задачи 2.3–2.5)

**Запись действий.** `tools.Options.Change func(ctx context.Context, path string, do func() Result) Result` — обёртка вокруг каждого действия, способного изменить копию: записи `write_file`/`edit_file` (`path` — путь от корня) и команды `terminal`, кроме команд из белого списка режима `readonly` (`path` пустой). У команды с согласия обёртка вызывается после согласия: чужие правки, пока вопрос ждал ответа, в действие не попадают. `nil` — без обёртки. `chat` держит один `snapshot.Repo` на проект (`Options.SnapshotRoot`, пусто — `snapshot.DefaultRoot`) и в обёртке, держа замок рабочей копии:
1. снимок «до» (`force` — `path`); не снят — действие не исполняется, модель получает ошибку, окно — событие `notice`;
2. `HEAD` пользователя (`gitx`, пусто — не репозиторий);
3. действие;
4. снимок «после»; не снят — действие записывается с пустым `After`, ход останавливается с состоянием `failed` и этой причиной.
Действие без изменений (деревья равны) не записывается. Снимки держит `keep = refs/fibe/<сессия>`. Снимок «после» снимается и при остановке хода: команда могла успеть что-то изменить.

**`history`, схема 3** — таблицы `actions` и `reverts`, столбец `messages.reverted_by`:

```go
type Action struct { ID int64; SessionID string; Turn int; Message int64; Tool, Before, After, Head string; CreatedAt time.Time }
func (s *Store) AddAction(ctx, Action) (Action, error)
func (s *Store) Actions(ctx, sessionID string, from int64) ([]Action, error) // Message >= from, по id

type RevertKind string  // all, files, dialog
type RevertState string // applying, done, undone, sealed
type RevertPath struct { Path, Mode, Blob string } // цель записи
type Revert struct { ID int64; SessionID string; Message int64; Kind RevertKind; Before, After string; Paths []RevertPath; State RevertState; CreatedAt time.Time }
func (s *Store) AddRevert(ctx, Revert) (Revert, error)        // applying; kind ≠ files — сообщения ≥ Message получают reverted_by
func (s *Store) FinishRevert(ctx, id int64, after string) error // applying → done
func (s *Store) UndoRevert(ctx, id int64) error                // done/applying → undone, reverted_by снимается
func (s *Store) SealReverts(ctx, sessionID string) error       // done → sealed
func (s *Store) LastRevert(ctx, sessionID string) (Revert, bool, error)
```

`Action.Message` — последнее сообщение диалога в момент действия: действие «после» сообщения `M`, если `Message >= M`. Откат и его отмена тоже записываются действиями (`revert`, `unrevert`): иначе следующий откат принял бы их правки за чужие.

**Сервис:**

```go
type RevertPreview struct { Message int64; Files []snapshot.PathPlan; Patch string; HeadMoved bool; Unavailable string }
var ErrBusy error // идёт ход
type RevertResult struct { Revert history.Revert; Written, Kept []string; Failed []FailedPath }
type FailedPath struct { Path, Error string }
func (s *Service) PreviewRevert(ctx, id string, message int64) (RevertPreview, error)
func (s *Service) Revert(ctx, id string, message int64, kind history.RevertKind, shown []snapshot.PathPlan, overwrite []string) (RevertResult, error)
func (s *Service) RetryRevert(ctx, id string) (RevertResult, error)
func (s *Service) Unrevert(ctx, id string, overwrite []string) (RevertResult, error)
```

- Во время хода диалога все три — `ErrBusy`; исполнение — под замком рабочей копии.
- **План.** Шаги — действия с `Message >= message`; `Changes` шага — от `Before` к `After`, при пустом `After` — к `Before` следующего действия или к текущему снимку (`AfterMissing`). Текущие записи — из нового снимка. `Unavailable` — `Before` первого действия убран сроком хранения. `HeadMoved` — `Head` первого действия не равен текущему.
- **`Revert`.** Пишутся пути `clean` и названные в `overwrite`; путь, которого нет в `shown` или чья `Current` в `shown` другая, остаётся и попадает в `Kept` (файл изменили после показа). `Patch` превью — от текущего снимка к `Compose` целей. Сообщение — своё сообщение пользователя этого диалога, иначе ошибка; при откате `applying` новый откат — ошибка, пока прежний не доведён или не отменён. Порядок: снимок перед откатом со ссылкой → `AddRevert` с целями → `Apply` → снимок после → действие `revert` → `FinishRevert`. Сбой записи — откат остаётся `applying`, `Failed` его называет. `kind = dialog` файлы не трогает.
- **`RetryRevert`** доводит `applying`: путь, чья текущая запись равна цели, уже возвращён; равна записи в `Before` — пишется; иначе — `Kept`.
- **`Unrevert`** — последний откат `done` или `applying`: шаг из одного изменения на путь — от записи в `Before` к цели; дальше как `Revert` без `shown`. Затем `UndoRevert` и действие `unrevert`.
- `Open` отдаёт последний откат (`State.Revert`): окно показывает `applying` после сбоя с перечнем и даёт повторить или отменить.

**Диалог при откате (задача 2.4).**
- `kind = all` и `dialog` помечают `reverted_by` сообщения `≥ message` и сжатия с `up_to ≥ message` (сжатие с таким `UpTo` содержит убранное); `UndoRevert` снимает обе пометки. Запрос к модели, учёт заполнения, уже вставленные скиллы и ручное сжатие считаются только по живым сообщениям и сжатиям; без действующего сжатия запрос собирается из несжатых сообщений и при переполнении сжимается заново. Сжатие после отката строится по живым сообщениям, его `UpTo` меньше `message`, поэтому отмена отката ему не мешает.
- `State.Messages` и `State.Compactions` отдают всё с пометками: лента прячет убранное, история даёт его прочитать.
- Откат диалога ставит в черновик текст сообщения (первый текстовый блок); отмена отката убирает черновик, если он ещё равен этому тексту.
- Откат только файлов: к следующему сообщению пользователя дописывается блок `<files-restored>` с путями всех законченных незапечатанных откатов `files` (`history.DoneReverts`), без повторов, удалённые — с пометкой `(removed)`; один раз.
- Новое сообщение запечатывает откаты (`SealReverts`) в начале хода; при откате `applying` сообщение не отправляется — файлы остались бы наполовину возвращёнными.
- Ход Claude собирается тем же `modelMessages`, отдельного пути нет: сценарий «Откат с Claude» покрыт тем же тестом запроса.

**Срок хранения (задача 2.5).** `chat.SnapshotRetention` = 30 дней от `UpdatedAt` диалога; откат и его отмена тоже обновляют `UpdatedAt`. `Service.Cleanup(ctx)` — синхронная уборка, приложение зовёт её при запуске в фоне: для диалогов старше срока, по проектам, под замком рабочей копии, перечитав `UpdatedAt` (диалог мог ожить, пока уборка ждала замка), — `Forget(refs/fibe/<сессия>/)`, и если что-то убрано — `Prune`. Последний снимок держит ещё и теневой индекс — его объекты остаются, это текущее состояние копии. Теневой репозиторий ищется `Existing`: проекта может уже не быть, новый репозиторий уборка не создаёт; `Has`, `Forget` и `Prune` работают из каталога теневого. После уборки `PreviewRevert` отдаёт `Unavailable` с причиной, `Revert` файлов — ошибку, откат диалога работает. `PreviewRevert` берёт замок рабочей копии: `gc` не удалит деревья, собранные для показа.

**Удаление диалога.** `Delete` убирает ссылки его снимков до удаления записи (иначе они пережили бы диалог), затем `Prune`. Сбой `Prune` удаления не останавливает: диалог удалён, ошибка возвращается, недостижимые объекты уберёт следующий `Prune`.

**Ответвление.** `Fork(ctx, id, message) (history.Session, error)` — своё живое сообщение пользователя, не во время хода (`ErrBusy`). `history.ForkSession` в одной транзакции создаёт диалог с `ParentID`, копирует живые сообщения `< message` с новыми id и их ходы с прежними номерами. Сжатия и действия не копируются: первый запрос при переполнении сожмёт заново, а откат ответвления видит только свои действия. Текст `message` — в черновике ответвления; название, модель, режим и ползунок — как у исходного.

### 8. Рой

`start_swarm {task, reason}` создаёт карточку в `pending` и сразу возвращает модели «ждёт решения пользователя»; ход заканчивается. Ждать внутри вызова нельзя: прогон идёт десятки минут.

Подтверждение → `Engine.DoTask` в фоне с `DoSpec` как у `cmdDo` и `OnEvent` в поток сессии. Ползунок — из переключателя диалога, потолок — из `config.Mode` (§9). Одна очередь прогонов на приложение: стенд держит `optimal_jobs` около трёх, это уже один рой.

Итог пишется сообщением в диалог; с профилем `lane: free` ставится ход в очередь, с платным — нет.

**Применение:** `git diff --binary <base>..fibe/<id>`, проверка `git apply --check`, затем `git apply` без `--index`, под мьютексом рабочей копии и со снимками, как любое действие.

### 8.1. Прогоны роя в `chat` (задачи 3.2–3.4)

**Карточка — как вопрос.** `start_swarm {task, reason}` есть только в `Build` и только при наборе инструментов проекта (`swarm-any-language`; до него — при отслеживаемом `go.mod`); в `Plan` вызов отклоняется с причиной. Годный вызов записывает прогон в состоянии `proposed` и карточку `swarm` с его номером, цикл кончается, ход остаётся `running` — как у `ask_user`, поэтому карточка переживает перезапуск (`Recover` её уже не трогает). `ConfirmSwarm` пишет `tool_result` «прогон N подтверждён и стоит в очереди, итог придёт отдельным сообщением» и продолжает ход; `RejectSwarm` — `tool_result` с ошибкой и пояснением и тоже продолжает. Ждать сам прогон внутри хода нельзя: он идёт десятки минут.

**Кнопка** (`ProposeSwarm`) пишет прогон `proposed` без карточки и без хода модели. Дальше путь общий.

```go
// history, шаг схемы 4
CREATE TABLE runs (id INTEGER PRIMARY KEY, session_id TEXT REFERENCES sessions ON DELETE CASCADE,
	card INTEGER NOT NULL DEFAULT 0, task, reason, slider, base TEXT, dirty TEXT /* JSON */, state TEXT,
	task_id, status, run_dir, error TEXT, paid_calls INTEGER, noted INTEGER, created_at, started_at, ended_at TEXT)
type RunState string // proposed, rejected, queued, running, finished, failed, interrupted
type Run struct { ID int64; SessionID string; Card int64; Task, Reason, Slider, Base string; Dirty []string
	State RunState; TaskID, Status, RunDir, Error string; PaidCalls int; Noted bool; CreatedAt, StartedAt, EndedAt time.Time }
func (s *Store) AddRun(ctx, Run) (Run, error)
func (s *Store) Runs(ctx, sessionID string) ([]Run, error)
func (s *Store) UpdateRun(ctx, Run) error
// Recover: queued → proposed (подтверждение заново), running → interrupted

// chat
type SwarmCard struct { ToolUseID string; Run int64 }
type SwarmState struct { Slider string; Ceilings map[string]int; Unavailable string; Runs []history.Run }
State.Swarm SwarmState
func (s *Service) ProposeSwarm(ctx, id, task string) (history.Run, error)
func (s *Service) EditSwarm(ctx, id string, run int64, task, slider string) error
func (s *Service) ConfirmSwarm(ctx, id string, run int64) error // HEAD ≠ base → ErrBaseMoved, base обновлён, ждёт снова
func (s *Service) RejectSwarm(ctx, id string, run int64, comment string) error
```

**Переключатель.** `SetSlider` принимает `cheap`, `balanced`, `quality`; если режиму задан `orchestrator`, меняет и модель диалога — действует со следующего хода, как `SetModel`. Новый диалог берёт положение последнего изменённого диалога проекта, первый — `balanced`. `Ceilings` — потолок `fibe do` каждого режима (`Mode.MaxPaidCalls`). Прогон получает положение диалога в момент предложения; карточка его меняет, идущий прогон — нет.

**Перед подтверждением** прогон знает `base` (`HEAD` проекта) и `dirty` — отслеживаемые изменённые и неотслеживаемые файлы (`git status --porcelain`): рой начнёт с коммита без них. `Unavailable` непуст, когда у проекта нет набора инструментов (`toolchain.Resolve`, `swarm-any-language`): кнопка и инструмент отказывают с причиной из определения набора. Исполнитель роя до подтверждения не вызывается.

**Сделано (3.2).** `history` схема 4 — таблица `runs` и `queued_at` (порядок очереди); `UpdateRun` пишет карточку, только пока её нет: прогон записывается раньше карточки. `turnModel.swarm` — причина, по которой `start_swarm` не объявлен. Событие `EventRun` несёт прогон при каждом изменении; `State.Swarm` собирает `Open`.

**Сделано (3.3).** `Options.Swarm SwarmEngine` (`DoTask`, `SelectTask` — `run.Engine` с журналом) и `Options.SwarmHistory`. Очередь — одна горутина на приложение (`kick`, `nextRun` под `s.mu`); прогон перед стартом сверяет `HEAD`, назначает `TaskID` и каталог. События прогона идут в поток диалога как `EventRunProgress`; `StopSwarm`, `ReselectSwarm`, `SwarmRunning`. Непереданные итоги (`noted = false`) `start` приписывает к первому сообщению хода.

**Сделано (3.4).** `ApplySwarm(ctx, id, run) (ApplyResult, error)`: только `READY_FOR_REVIEW` и `READY_FOR_REVIEW_UNJUDGED`, под замком рабочей копии, снимки до и после, действие `apply_swarm`. `ErrApplyConflict` и `ApplyResult.Conflicts` — при отказе `git apply --check` и при файле на месте каталога ветки; сбой самого `git apply` возвращает файлы ветки из снимка «до». Пути, сводящиеся к `.fibe`, — отказ до записи.

### 9. Режимы и настройки

```yaml
modes:                     # только общий конфиг, как sandbox
  quality:
    local: stand           # профиль кандидатов
    paid: claude-opus      # планировщик, судья, зонды, платный кандидат, эскалация
    candidates: 3
    max_paid_calls: 8      # вместе с планировщиком
    orchestrator: claude-opus   # читает только приложение
```

`Config.Mode(slider)` возвращает параметры с подставленными умолчаниями; им пользуются `resolveProfiles`, выбор `N`, `doCeiling`, `fibe select` (режим берётся из `report.slider`) и `fibe doctor --cheap`. Потолок `fibe run` = потолок режима − 1: это и есть нынешние 0 / 4 / 7. Нижняя граница 4 не случайна: `RunTask` понимает `MaxPaidCalls <= 0` как «взять умолчание», и потолок, съеденный планировщиком, дал бы прогону ещё четыре платных вызова. `DoTask` обязан проверять остаток сам и отказывать при нуле вне `cheap`. Сейчас `buildPlan` и `SelectTask` зовут `resolveProfiles` всегда с `balanced` — надо передавать настоящий режим. Чужое семейство проверяется при загрузке, чтобы ошибка не всплыла посреди прогона; если активная модель стенда меняет семейство, прежняя проверка в прогоне остаётся.

**Сделано (3.0).** `config.Mode` и `Config.Mode(name)` в `internal/core/config/modes.go`; ключи раздела проверяются по дереву YAML до разбора в структуру, состав — после слияния слоёв (`validateModes`). `RunTask` берёт из режима `N`, потолок (`Mode.RunCeiling`) и `probes: always`; отчёт и `bench.json` несут поле `mode`. `doCeiling` убран: потолок `fibe do` — `Mode.MaxPaidCalls`. Профиль планировщика — `plannerProfile(cfg, slider)`. Диалог: `write_file` и `edit_file` с человеком отказывают в записи в `.fibe` корня (`tools.fibeForbidden`, имя сравнивается без регистра, с «ﬁ» как «fi» и без невидимых знаков HFS+, плюс `os.SameFile`), команда `go`/`gofmt` с путём туда уходит в карточку.

Запись — правка дерева `yaml.Node`, а не `Marshal` структуры: так сохраняются комментарии и незнакомые поля. Порядок: прочитать, сверить SHA-256 с показанным, изменить узел, проверить результат той же функцией, что `Load`, записать через временный файл и `rename`. Настройки приложения — `~/.config/fibe/app.yaml`.

**Сделано (5.7).** `config.Save(globalDir, repoDir, repo, base, edits)` в `internal/core/config/write.go`. Дерево `yaml.Node` только находит место правки, а меняется сам текст. Скаляр меняется на месте, с комментарием строки. Запись целиком заменяется или удаляется вместе с комментарием над ключом; раздел, опустевший после удаления, уходит тоже. Новый ключ встаёт в конец своего раздела с отступом файла. Полная перезапись дерева `yaml.v3` теряет пустые строки и меняет оформление, а сценарий требует, чтобы менялось только значение. Каждая правка сверяется по смыслу: прежний документ плюс правка должны дать то же, что разбор нового текста. Если точная правка не сошлась (flow-раздел, необычная разметка), перезаписывается раздел верхнего уровня, содержащий правку, и сверка повторяется. Не сошлось и так — ошибка, файл не тронут. Результат проверяет `load` с новым содержимым слоя: правила и слоя, и собранного конфига, как у `Load`. Версия — SHA-256; при расхождении `ChangedError` несёт новое содержимое. Сверка повторяется и перед `rename`.

**Сделано (5.8).** `config.Describe(globalDir, repoDir)` описывает экран: оба слоя — файл, ошибка с путём и строкой, заданные ключи, собственные значения слоя. Ещё в описании собранный конфиг, действующие режимы и `Source` — какой файл задаёт каждый ключ. `Config.Uses(name)` называет ключи, где занят профиль, а `config.DeleteProfile` отказывает по ним. Настройки приложения — `config.LoadApp` и `config.SaveApp` (`app.yaml`, та же запись с версией). `chat.Options.Orchestrator` отдаёт новому диалогу модель оркестратора из `app.yaml`. Проверку профиля без платного вызова делают `stand.Client.Check` и `ListModels`. Привязка окна — `gui/internal/app/settingsapi.go`, экран — `gui/frontend/src/settings/`.

**Сделано (5.1–5.6).** Описано в решениях 71–78 `proposal.md`: файлы — `internal/core/files`, документы и схемы — `gui/frontend/src/files`, изменения и дифы — `chat.Changes` и `gui/frontend/src/changes`, прогоны — `internal/core/runs` и `gui/frontend/src/runs`, карточка прогона — `gui/frontend/src/swarm`.

**Сделано (5.9).** `config.AppSettings` хранит список команд, срок снимков (`Retention`), режим новых диалогов и песочницу роя. Сервис диалогов читает их через `chat.Options.App`. `chat.Options.Sandbox` собирает песочницу прогона через `sandbox.ForUser`. `Service.ProjectData` и `Service.DeleteProject` дают размер данных проекта и удаляют его диалоги со снимками (`snapshot.Repo.Size`, `Remove`). `skills.Skill.ShellCommands` — команды вставок, которые экран показывает перед разрешением. В окне — `prefs.ts` (настройки `ui_state` с подпиской) и разделы экрана в `gui/frontend/src/settings/`.

### 10. Окно

Wails 3, React + TypeScript + Vite. React — потому что его лучше всего знают модели, которые будут писать и править этот код. Подсветка — `shiki`, Markdown — `markdown-it` + `DOMPurify`, диаграммы — `mermaid`, `@plantuml/core`, D2 из Go; всё встроено в бинарник и загружается при первом использовании. Лицензии проверяются до подключения (задача 5.3).

```
┌ проект ▾ ┬ ● лимитер ┬ ? парсер ┬ + ──────────────────────────────┐
│ История  │ вы: почини лимитер                 │ a.go  README.md   │
│  сегодня │ ▸ прочитал 4 файла                 │                   │
│  · …     │ ┌ вопрос ────────────────────────┐ │  просмотр файла / │
│ Файлы    │ │ ◉ вернуть ошибку (рекомендую)  │ │  диф / прогон     │
│  ▸ cmd   │ │ ○ игнорировать                 │ │                   │
│  ▸ …     │ │ ○ свой ответ: [            ]   │ │                   │
│ Прогоны  │ └────────────────────[Ответить]──┘ ├ Агенты (3) ─────▾ ┤
│  · …     │ ┌────────────────────────────────┐ │ оркестратор   42% │
│          │ │ сообщение… @файл /скилл        │ │ ├ поиск a.go   8% │
│          │ │ Build▾ qwen▾ [Cheap|Bal|Power] │ │ └ рой fix-lim 3/3 │
│          │ └──── контекст ▓▓▓░░|░ 42 % ─────┘ │   c1 edit x  31%  │
└──────────┴────────────────────────────────────┴───────────────────┘
```

**Вид** — по макету, одобренному владельцем (решение 83): палитры обеих тем в переменных CSS (`gui/frontend/src/style.css`), шрифты системные, заголовок окна рисует страница.

**Безопасность webview.** CSP: `default-src 'none'`, скрипты только свои, `connect-src` — только мост Wails. HTML из Markdown чистится; навигация окна запрещена; внешняя ссылка идёт через метод Go, который принимает только `http`, `https`, `mailto`. Файлы проекта отдаёт метод Go с проверкой пути, а не файловый сервер.

**PATH.** Приложение из Finder не видит `PATH` шелла. При запуске один раз выполняется `$SHELL -l -i -c` с печатью `PATH` между метками и сроком 5 секунд; при неудаче — `PATH` процесса плюс обычные каталоги, а экран окружения называет причину.

**Слежение за файлами** — опрос git status и открытых файлов раз в секунду при активном окне и после каждого действия диалога; наблюдатель за всем деревом на macOS упирается в число дескрипторов.

### 11. Проверка

- Ядро — `go test` на `t.TempDir()`: фальшивая модель с заранее заданными ответами, поддельный `claude` скриптом, стаб `Executor` для роя.
- `gui/` — `go test` привязок; фронтенд — `vitest` и проверка типов. Гейт корня его не трогает; проверка `gui` — отдельная команда `scripts/check-gui.sh`.
- Рой `fibe` умеет только Go, поэтому этапы 1–4 ведёт он, фронтенд — исполнитель.

## Risks / Trade-offs

- [Локальная модель слаба как оркестратор: не спрашивает, зацикливается] → этап 1 кончается живой проверкой десяти задач до того, как начато окно; запасные ходы — Claude по умолчанию или подход B.
- [Команда, одобренная пользователем, портит что-то вне рабочей копии] → откат этого не вернёт, окно отката говорит это прямо.
- [Правка человека во время исполнения команды диалога запишется на диалог] → окно сужено до одного инструмента; диф виден до отката.
- [Первый снимок большого репозитория долгий] → показывается ход; дальше работает индекс.
- [Вложенные репозитории и подмодули] → их содержимое не в снимке; окно отката называет такие каталоги.
- [Приложение убито посреди прогона: дочерний `claude` или команда могут доработать до своего срока] → так же, как у убитого `fibe` сегодня; после запуска прогон показан прерванным.
- [Настроенный режим меняет результаты `fibe bench`] → параметры пишутся в `bench.json`, сравнение называет отличия.
- [Рой и диалог делят один стенд] → ответы во время прогона медленнее; карточка прогона это показывает.
- [Флаги и поток `claude` меняются] → разбор терпит незнакомые события; живая проверка — в этапе 6 и при обновлении `claude`.
- [Вопрос внутри вызова MCP ждёт часами] → срок задаёт поле `timeout` сервера в `--mcp-config` (7 суток) и `MCP_TOOL_TIMEOUT`; при обрыве ход продолжается новой сессией по §6.2.
- [Формат потока `claude` меняется между версиями] → незнакомые строки и события пропускаются; без `init` при продолжении — новая сессия, без `result` — сбой хода с хвостом stderr.
- [Webview на Linux зависит от версии WebKitGTK] → требуемая версия — в README, проверка запуском в выпуске.

## Migration Plan

Этапы вливаются по порядку, каждый оставляет `main` рабочим. До этапа 4 пользователь изменений не видит; приложение попадает в выпуск только с этапом 7. Если от приложения придётся отказаться, его задание убирается из workflow отдельным решением: CLI от приложения не зависит. Сбой сборки таким решением не считается и останавливает выпуск. Данные приложения лежат в двух путях и удаляются без последствий для `fibe`.
