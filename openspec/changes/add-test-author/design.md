# Design

## Context

Мотивация и объём — `proposal.md`, требования — дельты `specs/`. Текущее состояние кода:

- `run.Engine.runTask` (`internal/core/run/run.go`): `PrepareFrozenBase` → рабочая копия `preflight` на `frozenSHA` → `gate.BuildManifest` → `gate.Preflight` → `Cleanup` → создание `RunReport` → `task.md` → рой. Без `--frozen-tests` `frozenSHA == baseSHA`.
- `gate.Preflight` в `red_green` при зелёном гейте возвращает `errors.New("гейт уже зелёный на базовом коммите в режиме red_green: нужен падающий тест или --gate-mode regression")`, и вызывающий не может отличить его от других ошибок, кроме как по тексту.
- `probe_author` (`selector.RunBlindProbes`) — образец: рабочая копия на `FrozenBase`, агент в `executor.ModeTestOnly`, сбор `ws.ChangesSince(FrozenBase)` (`Added`/`Modified`/`Deleted`), правки базы игнорируются и называются в отчёте (D-013). `executor.ModeTestOnly` инструменты не ограничивает, ограничение даёт сбор файлов.
- `gitx.PrepareFrozenBase` коммитит файлы рабочего дерева пользователя поверх `baseRef` во временной рабочей копии `.fibe/wt/<id>-frozenbase`. `CreateResultBranch` переносит `diff baseSHA..frozenSHA` в первый коммит ветки. Значит, тесты, закоммиченные в `frozenSHA`, попадут в ветку без новых правок.
- `fibe select` читает `frozen_sha` из `report.json` и пишет только `report.json`/`judge.json` (`saveSelectArtifacts`), так что файлы `test_author<N>.*` он не трогает.
- Платные точки (`probes`, `judge`, `escalate`) увеличивают `report.PaidCalls` сразу после возврата вызова при любом исходе, до проверки `ctx.Err()`.

## Goals / Non-Goals

**Goals:**
- Шаг `test_author` — отдельный пакет ядра, который проверяется на стабах `Executor` и `t.TempDir()` без сети и GPU.
- Остальной конвейер (рой, зонды, судья, `repair`, `escalate`, ветка, `fibe select`) не меняется: на вход ему подаётся другой `frozenSHA` и дополненный текст задачи.

**Non-Goals:**
- Узел `test_author` в DAG планировщика и валидатор плана — это `add-planner-and-do`.
- Ограничение `test_author` пакетами `--pkgs`, проверка качества тестов другой моделью, повторы с обратной связью.

## Decisions

1. **Сентинел зелёной базы (`internal/core/gate`).**
   ```go
   // ErrBaseGreen — в режиме red_green гейт на базовом коммите зелёный: падающего теста нет.
   var ErrBaseGreen = errors.New("гейт уже зелёный на базовом коммите в режиме red_green")
   ```
   `Preflight` в ветке `res.Passed` возвращает `fmt.Errorf("%w: нужен падающий тест или --gate-mode regression", ErrBaseGreen)`, и текст ошибки остаётся прежним. `run` распознаёт её через `errors.Is`. *Альтернатива* — отдельный вызов `gate.Run` в `run` до `Preflight`. Отклонена: гейт запустился бы дважды, а классификация срока и отмены разошлась бы с `Preflight`.

2. **Пакет `internal/core/testauthor` — одна попытка.**
   ```go
   // AgentExecutor — узкий интерфейс исполнителя на стороне testauthor.
   type AgentExecutor interface {
       Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
   }

   // Options — параметры одной попытки test_author.
   type Options struct {
       TaskID       string
       TaskPrompt   string
       BaseCommit   string // коммит, на котором гейт зелёный
       Attempt      int    // номер попытки: 1, 2
       Profile      config.Profile
       GateCmd      string
       GateTimeout  time.Duration
       AgentTimeout time.Duration
   }

   // Attempt — итог одной попытки test_author (элемент test_author.attempts в report.json).
   type Attempt struct {
       Attempt      int         `json:"attempt"`
       Lane         config.Lane `json:"lane"`
       ProfileName  string      `json:"profile"`
       Model        string      `json:"model,omitempty"`
       Family       string      `json:"family,omitempty"`
       Files        []string    `json:"files,omitempty"`         // новые тестовые файлы, по алфавиту
       IgnoredFiles []string    `json:"ignored_files,omitempty"` // отброшенные пути, по алфавиту
       Accepted     bool        `json:"accepted"`
       Failure      string      `json:"failure,omitempty"`
       CommitSHA    string      `json:"commit_sha,omitempty"`    // коммит Files поверх BaseCommit
       InputTokens  int         `json:"input_tokens"`
       OutputTokens int         `json:"output_tokens"`
       DurationSec  float64     `json:"duration_sec"`
       Patch        string      `json:"-"` // дифф BaseCommit..CommitSHA
       GateOutput   string      `json:"-"`
   }

   // Run выполняет одну попытку test_author. Отклонённая попытка — Accepted == false
   // с причиной в Failure и nil-ошибкой; ошибка — только отмена контекста
   // (errors.Is(err, context.Canceled)) либо системный сбой (git, файловая система).
   func Run(ctx context.Context, repo *gitx.Repo, exec AgentExecutor, opts Options) (Attempt, error)
   ```
   Порядок внутри `Run`:
   1. Рабочая копия `test-author<N>` на `BaseCommit` (всегда `git worktree`, не снимок: нужен `ChangesSince`, как у `probe_author`). При `--isolated-snapshot` шаг выполняется так же: снимок защищает кандидатов в `fibe bench`, а `probe_author` уже работает в `git worktree`. Рабочие копии `manifest` (п. 4) и кандидатов по-прежнему следуют `spec.IsolatedSnapshot`.
   2. `exec.Run` с `Mode: executor.ModeTestOnly`, `Profile`, `Timeout: AgentTimeout`. Промпт начинается строкой `Ты — автор воспроизводящих тестов (test_author).`, содержит текст задачи и правила: только новые файлы `*_test.go` и `testdata/`; существующие файлы не изменять; реализацию не писать; тест должен падать на текущем коде, потому что требуемого поведения ещё нет; новые символы называть так, как они названы в задаче; не запускать `git commit`. Строки `probe_author` в промпте нет: тесты-стабы отличают вызов `test_author` по подстроке `(test_author)`.
   3. Ошибка `exec.Run`: при `ctx.Err() != nil` — ошибка с `%w`. Иначе попытка отклонена (`запуск агента: …`): упавший локальный стенд не должен мешать платной попытке. `IsError || TimedOut` — попытка отклонена (`агент недоступен: <причина>`; причина — текст ответа либо `таймаут`/`флаг ошибки исполнителя`, обрезанный по рунам до 300). `selector.agentUnavailableReason` приватная, а зависимость `testauthor → selector` лишняя, поэтому в `testauthor` своя неэкспортируемая `unavailableReason` с той же логикой (дублирование ~15 строк; вынос в общий пакет — follow-up).
   4. `ws.ChangesSince(BaseCommit)`: путь из `Added` с суффиксом `_test.go` или с сегментом `testdata/` идёт в `Files`, всё остальное (`Added` нетестовые, `Modified`, `Deleted`) — в `IgnoredFiles`. *(fix1)* Путь из `Added`, который в рабочей копии не обычный файл (`os.Lstat`: символическая ссылка, каталог — вложенный git-репозиторий или ссылка на каталог, прочее), идёт в `IgnoredFiles` при любом имени, и его содержимое не читается: иначе `os.ReadFile` пошёл бы по ссылке агента и закоммитил файл хоста (например, ключ) в `frozen_sha` и ветку, а ссылка на каталог давала бы системную ошибку шага.
   5. Нет ни одного `*_test.go` в `Files` — отказ `новых тестов нет`. Каждый `*_test.go` из `Files` проверяется `parser.ParseFile(…, parser.SkipObjectResolution)`. Ошибка разбора — отказ `синтаксическая ошибка в <путь>: <ошибка>`, гейт не запускается.
   6. Содержимое `Files` читается с диска и коммитится `repo.CommitFiles` (п. 3) с `Name: "test-author<N>-commit"` и сообщением `fibe: test_author tests <TaskID>`. Результат — `CommitSHA` и `Patch`.
   7. Рабочая копия `test-author<N>-gate` на `CommitSHA` (чистая: отброшенные правки агента в неё не попадают), затем `gate.Run(ctx, dir, GateCmd, GateTimeout)`. Ошибка с отменой — ошибка `Run`. `TimedOut` — отказ `гейт не уложился в срок <срок>`. `Passed` — отказ `тесты не падают на базе: задача не воспроизведена`. Иначе — `Accepted = true`. `GateOutput` заполняется во всех случаях, когда гейт отработал. При отказе на шаге 7 обнуляется только `CommitSHA` (висящий коммит безвреден); `Patch` остаётся, чтобы в `test_author<N>.patch` был виден тест, который не упал или не уложился в срок *(fix1: ветка `fibe/add-test-author` обнуляла и `Patch`)*. При отказах до коммита (шаги 3–5) `Patch` пуст.
   Обе рабочие копии удаляются в `defer` через `Cleanup(context.Background())`.

3. **`gitx.Repo.CommitFiles`.**
   ```go
   // CommitFilesOptions — коммит набора файлов поверх Parent.
   type CommitFilesOptions struct {
       TaskID  string
       Name    string            // суффикс временной рабочей копии .fibe/wt/<TaskID>-<Name>
       Parent  string
       Files   map[string][]byte // относительный путь (через «/») -> содержимое
       Message string
   }

   // CommitFiles создаёт коммит с Files поверх Parent во временной рабочей копии,
   // не меняя ветки, HEAD и рабочее дерево пользователя; возвращает SHA коммита
   // и дифф Parent..SHA (git diff --binary).
   func (r *Repo) CommitFiles(ctx context.Context, opts CommitFilesOptions) (sha, patch string, err error)
   ```
   Реализация повторяет `PrepareFrozenBase`: `os.RemoveAll` каталога `.fibe/wt/<TaskID>-<Name>` (остаток прошлого прогона с тем же `--id`), `addWorktree`, запись, `git add -A`, `commit` с `user.name=openfibe`, `rev-parse`, `removeWorktree` в `defer`. Путь, который после `filepath.Clean` абсолютный или выходит за корень (`..`), — ошибка. Пустой `Files` — ошибка. *Альтернатива* — коммит прямо в рабочей копии агента после `git reset` отброшенного. Отклонена: агент мог оставить там игнорируемые файлы, сборочный мусор и вложенные репозитории, а чистая копия гарантирует, что в коммите ровно `Files`.

4. **Встраивание в `run` (`internal/core/run`).**
   - `StageTestAuthor Stage = "test_author"`.
   - ```go
     // TestAuthorReport — шаг test_author в отчёте прогона.
     type TestAuthorReport struct {
         Files    []string             `json:"files,omitempty"` // файлы принятой попытки
         Attempts []testauthor.Attempt `json:"attempts"`
     }
     ```
     `RunReport.TestAuthor *TestAuthorReport \`json:"test_author,omitempty"\`` ставится рядом с `Candidates`.
   - Предполётная проверка: при `errors.Is(pErr, gate.ErrBaseGreen) && len(spec.FrozenTests) == 0` это не ошибка, а флаг `needTestAuthor`. Остальные ошибки обрабатываются как сейчас.
   - `RunReport` и первая запись `task.md` (исходный текст) создаются как сейчас, сразу после предполётной проверки. Шаг `test_author` идёт после них и до `swarmOpts`.
   - Перед первой попыткой `report.TestAuthor = &TestAuthorReport{Attempts: []testauthor.Attempt{}}` (пустой, но не `nil` срез: в `report.json` `attempts` — `[]`, а не `null`).
   - Попытки строит функция `testAuthorProfiles(slider, local, paid)`: `cheap` → `[local]`, `balanced` → `[local, paid]`, `quality` → `[paid]`. Перед платной попыткой проверяется `report.PaidCalls < spec.MaxPaidCalls`; если нельзя, попытка пропускается. Перед каждой выполняемой попыткой — `em.start(StageTestAuthor)`. После `testauthor.Run` платная попытка увеличивает `report.PaidCalls` при любом исходе (как у `probes`/`judge`), затем `ctx.Err()` → `interruptedReport`. Прерванная попытка в `Attempts` не добавляется. На каждом пути ошибки шага, включая перестройку манифеста после принятой попытки, сначала проверяется `ctx.Err()` → `interruptedReport`; иначе это системная ошибка: `report.Error`, `saveJoin(saveArtifacts, report, fmt.Errorf("шаг test_author: %w", err))`. После перестройки манифеста и перезаписи `task.md` есть ещё одна проверка `ctx.Err()` → `interruptedReport` до `swarmOpts`. Токены локальной попытки прибавляются к `LocalInTokens`/`LocalOutTokens`.
   - Принятая попытка: `frozenSHA = a.CommitSHA`, `report.FrozenSHA = frozenSHA`, `report.TestAuthor.Files = a.Files`, `spec.TaskPrompt += "\n\nЗамороженные тесты задачи (написал test_author, изменять их нельзя): " + strings.Join(a.Files, ", ")`, `task.md` перезаписывается тем же `writeOrRemove` с отброшенной ошибкой: при сбое файла нет, и `fibe select` потребует `--spec` (поведение D-016). `spec.TaskPrompt` меняется до построения `swarmOpts`, поэтому дополненный текст сам доходит до роя, `repair(1)`/`escalate(1)` (`Base: swarmOpts`), `probe_author` и судьи. Манифест строится заново: рабочая копия `manifest` на новом `frozenSHA` → `gate.BuildManifest(path, nil)` → `Cleanup`. Старый манифест, снятый на базе без тестов, не защитил бы новые файлы от `DQ_TEST_TAMPERED`.
   - Ни одна попытка не принята (в том числе нет ни одной выполнимой попытки): `report.Status` остаётся `NEEDS_HUMAN`, `report.Error = "test_author: ни одна попытка не принята"`, `report.WallSeconds`, `return report, saveJoin(saveArtifacts, report, nil)`. Ошибки выполнения нет, код выхода `1` — по статусу.
   - `saveArtifacts`: для каждой попытки из `rep.TestAuthor.Attempts` — `writeOrRemove(test_author<N>.patch, Patch)` и `writeOrRemove(test_author<N>.gate.log, GateOutput)` с отброшенной ошибкой: `fibe select` их не читает, а не записавшийся файл всё равно удаляется, чтобы не остался файл прошлого прогона.
   *Альтернатива* — шаг `test_author` внутри `swarm`. Отклонена: у роя нет отчёта и бюджета платных вызовов, а `test_author` меняет `frozenSHA` и манифест, которые рой получает готовыми.

5. **Сводка `cmd/fibe`.**
   ```go
   // testAuthorNotes возвращает строки сводки о шаге test_author (nil, если шаг не выполнялся).
   func testAuthorNotes(rep *run.RunReport) []string
   ```
   На каждую попытку по порядку: принятая — `test_author (<lane>, попытка <N>): тесты <files через ", ">`, отклонённая — `test_author (<lane>, попытка <N>) отклонён: <failure>`. Если у попытки есть `IgnoredFiles`, следом идёт строка `Изменения test_author вне новых тестов отброшены: <files>`. `printRunSummary` печатает их сразу после первой строки сводки (`Задача: … | Статус: …`), до строки стенда *(fix1: текст выровнен с кодом и с заданием роя)*. Чистая функция по образцу `probeTamperNote` проверяется без запуска прогона.

6. **Замороженные тесты** (пишет оркестратор до роя, по одному на сценарий):
   - `internal/core/gate/base_green_test.go`: `Preflight` в `red_green` с гейтом `true` — `errors.Is(err, ErrBaseGreen)`, текст прежний (содержит `--gate-mode regression`); гейт `exit 1` — без ошибки; `regression` с `exit 1` — ошибка, но не `ErrBaseGreen`.
   - `internal/core/gitx/commit_files_test.go`: коммит двух файлов (вложенный каталог) поверх коммита — родитель равен `Parent`, `git diff --name-only Parent SHA` — ровно эти пути, `patch` их содержит; HEAD, ветка и `git status --porcelain` репозитория не изменились; `../x` и абсолютный путь — ошибка; пустой `Files` — ошибка; рабочая копия `.fibe/wt/<id>-<name>` после вызова удалена.
   - `internal/core/testauthor/testauthor_test.go` (репозиторий на `t.TempDir()`: `go.mod`, `calc.go` с `Add` = `a - b`, без тестов; гейт `go test -count=1 ./...`; стаб пишет файлы в `req.WorkDir`): красный тест → принят, `CommitSHA` содержит файл, `Patch` его называет, `GateOutput` непуст; тест на несуществующий `Mul` → принят; стаб ничего не пишет → отказ `новых тестов нет`; `testdata/x.txt` без `*_test.go` → отказ; изменён `calc.go` и создан тест → `IgnoredFiles = ["calc.go"]`, в `CommitSHA` `calc.go` не изменён, а RED проверяется без правки `calc.go`; правка существующего `*_test.go` базы — в `IgnoredFiles`; тест по пути из `.gitignore` базы (и больше ничего) → отказ `новых тестов нет`; синтаксическая ошибка → отказ с путём, гейт не запускался (гейт-обёртка пишет файл-маркер); зелёный тест → отказ `не падают`; гейт `sleep 5` при сроке `300ms` → отказ со сроком; `IsError` и `TimedOut` агента → отказ `агент недоступен`; ошибка `exec.Run` без отмены → отказ; отмена контекста во время агента и во время гейта → ошибка с `context.Canceled`; промпт содержит `(test_author)`, текст задачи и не содержит `probe_author`; `Mode == ModeTestOnly`, `Profile` передан; рабочих копий в `.fibe/wt` после `Run` нет.
   - `internal/core/run/test_author_test.go` (`initDemoRepo`, но `FrozenTests: nil`; гейт `go test -count=1 ./...` на базе зелёный; стаб различает `test_author` по `(test_author)`, кандидата — по `ModeImplement`, судью — `isJudgeCall`): `--balanced`, локальная принята → `paid_calls` равно числу вызовов судьи, `report.json.test_author.files`, одна попытка `lane=free`, `frozen_sha != base_sha` и содержит тест, запрос каждого кандидата и `task.md` содержат путь теста, кандидат, удаливший тест, получает `DQ_TEST_TAMPERED`, ветка победителя в первом коммите содержит тест, `test_author1.patch`/`.gate.log` на месте, токены локальной попытки в `local_*_tokens`; локальная отклонена (пусто), платная принята → две попытки, `paid_calls` включает 1 за `test_author`, два `stage_start test_author` между `preflight` и `swarm`; обе отклонены → `NEEDS_HUMAN`, `err == nil`, `paid_calls == 1`, кандидаты не вызывались, `report.json` с двумя причинами; `--cheap` отклонена → платного вызова нет, `paid_calls == 0`; `--quality` → первая попытка платная, локальная `test_author` не вызывалась; `MaxPaidCalls`, исчерпанный до шага, невозможен (шаг идёт первым, а `MaxPaidCalls <= 0` заменяется значением по умолчанию), поэтому сценарий бюджета проверяется на `--balanced` с `MaxPaidCalls: 1`: `test_author` берёт единственный платный вызов, судья не вызывается, `paid_calls == 1`; гейт красный на базе без `FrozenTests` → `test_author` не вызывался, `test_author` в отчёте нет; `FrozenTests` с зелёным гейтом → ошибка `ErrBaseGreen` без вызовов исполнителя (страховка); `regression` → не вызывался; прерывание во время платной попытки → `INTERRUPTED`, `paid_calls == 1`, `report.json` есть, кандидатов нет; прерывание во время гейта попытки (гейт-обёртка ждёт файл-маркер) → `INTERRUPTED`; рабочее дерево и HEAD пользователя не изменились; прерывание во время локальной попытки → `INTERRUPTED`, `paid_calls == 0`, `test_author.attempts == []`, платного `test_author` не было; запросы `probe_author` (`ForceProbes`) и судьи содержат путь теста; все кандидаты красные → запросы `repair(1)` и эскалации содержат путь теста; судья недоступен → `JUDGE_UNAVAILABLE`, затем `SelectTask` собирает ветку, первый коммит которой содержит тест; системный сбой — каталог `.fibe/wt/<id>-test-author1/sub/f` при `sub` с правами `0o555` (`RemoveAll` не удаляет, `git worktree add` падает; тест пропускается под суперпользователем) → `NEEDS_HUMAN`, `err != nil`, текст называет `test_author`, кандидаты не вызывались.
   - `cmd/fibe/test_author_note_test.go`: `testAuthorNotes` — принятая платная после отклонённой локальной (две строки, причина и путь), `IgnoredFiles` → строка с путём, `TestAuthor == nil` → `nil`; тест исходников: `printRunSummary` вызывает `testAuthorNotes`.

## Risks / Trade-offs

- [Тест с ошибкой типов при вызове существующего API принимается как RED, а задача становится невыполнимой] → три красных кандидата, `repair`, `escalate` и `NEEDS_HUMAN`; дорого, но честно. Если журнал покажет, что такое бывает часто, — follow-up: классифицировать вывод `go vet` по `undefined:`.
- [Локальная модель пишет слабый тест (проверяет не то), и рой «чинит» не ту проблему] → судья по-прежнему сравнивает кандидатов с текстом задачи, а не с тестом. Для собственного dogfooding'а оркестратор продолжает передавать `--frozen-tests`: шаг для этого случая не включается.
- [Рефакторинг без `--gate-mode regression` тратит до одного платного вызова] → шаг отклоняется, получается `NEEDS_HUMAN` с причиной, а сводка показывает, что происходило.
- [Отчёт теперь создаётся до шага, который может длиться минуты] → это уже так для роя. Прерывание до конца предполётной проверки по-прежнему без отчёта.
- [Шаг добавляет два гейта (база и попытка) к прогону без готового теста] → цена одного гейта проекта (~2 мин) за попытку. Это меньше, чем ручная подготовка теста.

## Migration Plan

Обратная совместимость: прогоны с `--frozen-tests` и с красной базой ведут себя как раньше. Новое поведение — только там, где раньше была ошибка предполётной проверки. Откат — `git revert` слияния.
