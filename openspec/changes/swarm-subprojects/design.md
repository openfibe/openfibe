## Context

Сейчас набор инструментов (`internal/core/toolchain`) определяется так: ключ `toolchain` конфига, иначе единственный манифест в корне (`git ls-tree` по базе). Гейт исполняется как `sh -c <cmd>` в корне рабочей копии (`gate.RunIn`). Терминал кандидата (`native/tools`) исполняет команды без шелла в корне. Планировщик выбирает `pkgs` только для Go в корне.

## Goals / Non-Goals

**Goals:**
- монорепозиторий без манифеста в корне работает с роем без настройки;
- модель по-прежнему не пишет команды оболочки, команда строится fibe;
- репозитории с манифестом в корне ведут себя как раньше.

**Non-Goals:**
- задача на два подпроекта сразу;
- зонды в подпроекте;
- распознавание посторонних падений на базе до роя.

## Decisions

### 1. `Toolchain.Dir` и сборка набора подпроекта
У `toolchain.Toolchain` появляется поле `Dir`: каталог от корня через `/`, пустой у корня. Набор подпроекта строится из встроенного:
- `Check` и `Setup` получают префикс `cd './<dir>' && ` (`./` — чтобы `cd` не искал каталог по `CDPATH` пользователя);
- `Deps` получают префикс `<dir>/`;
- `TestHint` начинается с `The project is in <dir>/: its check and commands run there. `;
- `Probes = false`;
- `Source = "manifest <dir>/<файл>"`.

Метод `Cmd(c)` добавляет префикс `cd` и нужен также гейту из `pkgs`. Имя каталога проходит белый список символов, поэтому кавычек хватает.

Альтернатива — `go -C`, `npm --prefix` и `--manifest-path` для каждого набора. Её отвергли: это своя форма на каждый набор, а `pytest` такой формы не имеет.

### 2. Поиск подпроектов
`toolchain.Projects(ctx, repo, ref)` делает один `git ls-tree -r --name-only -z <ref>^{tree} --`, группирует манифесты по каталогу и применяет правила спеки:
- слабый `requirements.txt`;
- пропуск каталогов;
- символы в пути;
- ровно один набор в каталоге.

Корень в список не входит. `ResolveAt` при отсутствии манифеста в корне (и без ключа) зовёт `Projects`:
- 0 подпроектов — прежняя `ErrNoToolchain` с припиской о подкаталогах;
- 1 подпроект — его набор;
- больше одного — `*ProjectsError{Projects}`. Он разворачивается в `ErrNoToolchain` (`Unwrap`), чтобы прежние проверки `errors.Is` и коды выхода не менялись. Текст ошибки: `several projects in the repository: a (go), b (node) …; choose one with --project <dir> or set the toolchain key …`, первые 20 и общее число.

Корень с одним манифестом подпроекты не ищет. Корень с несколькими манифестами даёт прежнюю ошибку.

`Pick(projects, dir)` выбирает подпроект по каталогу. `Summary(projects)` даёт строку для `doctor` и настроек: `subprojects: a (go), b (node)`, первые 20 и число.

### 3. Hash Lock
`IsTest` у набора с `Dir`: свои шаблоны от корня, свои шаблоны от `Dir` и шаблоны `**/…` всех встроенных наборов. Корневой набор не меняется.

### 4. Планировщик
У `planner.Plan` появляется поле `Project string` (`json:"project,omitempty"`): старые планы читаются, у корневого набора поле не пишется. У `PromptInput` появляется поле `Projects []toolchain.Toolchain` и общее число `ProjectsTotal`. Режим подпроектов включается, если `Projects` не пуст:
- `SchemaForProjects(dirs)`: схема с `pkgs` и `project` (enum каталогов), оба обязательны;
- промпт: список `- <dir> (<набор>)`, правила гейта (у `go` — `pkgs` от каталога подпроекта, у других `pkgs` пуст, `gate_cmd` — как раньше) и подсказки о тестах по каждому встречающемуся набору.

`ValidateFor(p, repoDir, tc)` проверяет пакеты от `repoDir/tc.Dir`. `ValidateProject(p, projects)` возвращает набор подпроекта или ошибку `project: …`. `GateCommandFor(tc)` при `pkgs` даёт `tc.Cmd("go build ./... && go vet <pkgs> && go test -count=1 <pkgs>")`. Иначе он даёт `gate_cmd`: команда конфига исполняется в корне, как раньше.

### 5. Движок `run`
- `buildPlan`: если набор не задан, вызывается `ResolveAt`. На `ProjectsError` включается режим подпроектов: `spec.Projects`, набор выбирается по ответу. Сохранённый `planner.Saved` несёт `Project`.
- `DoTask`:
  - план с `Project`: набор — `Pick(Projects(...), project)`. Ключ `toolchain` вместе с планом подпроекта — ошибка. Подпроекта нет — ошибка, называющая каталог;
  - после `buildPlan` набор выбирается из `spec.Projects` по `saved.Project`;
  - гейт — `GateCommandFor(tc)`.
- `RunSpec.Project` и `resolveToolchain`: `--project` выбирает подпроект через `Pick(Projects())`, вместе с ключом `toolchain` — ошибка. `--pkgs` оборачивается через `tc.Cmd`.
- Зонды: при `!tc.Probes` и `tc.Dir != ""` в `probes_unavailable` пишется `probes are not supported in a subproject`.
- `DoctorWith`: на `ProjectsError` строка набора успешна и содержит `Summary`. В `PATH` проверяются программы каждого встречающегося набора.
- Красная база: `report.BaseCheckOutput` (`base_check_output`) — хвост 2000 байт вывода предполётного гейта. Пишется, если `red_green`, гейт красный, `FrozenTests` пусты и `test_author` не запускался. `gate.PreflightIn` в `regression` добавляет хвост вывода в ошибку.

### 6. Терминал кандидата
`tools.Options.Toolchain.Dir != ""` в режимах записи без явного `Allow`:
- `dirCmds` = `tc.Commands`; у встроенного `go` это `go` и `gofmt`;
- команда, подходящая под `dirCmds`, проверяет аргументы от `root/Dir` (`resolveFrom(base, p, write)`, проверка «внутри корня» — по-прежнему от `root`);
- на машине пользователя команда исполняется с рабочим каталогом `root/Dir` и `PWD=root/Dir`;
- в песочнице исполняется `sh -c 'cd -- "$1" && shift && exec "$@"' sh <dir> <слова…>`: слова идут позиционными аргументами, а не текстом оболочки, контейнер монтирует тот же корень.

Описание `terminal` дополняется строкой `Project commands run in the project directory <dir>/; paths in their arguments are relative to it.`. Для удобства грепа в спеке закреплено `run in the project directory <dir>/`.

`GOWORK` считается от корня копии, как раньше. `go.work` копии лежит выше каталога модуля, и go находит его сам.

### 7. Чат и настройки
- `chat.swarmUnavailable`: на `ProjectsError` рой доступен.
- `chat.endRun`: если статус не из «годных и прерванных», `r.Error` пуст и `rep.BaseCheckOutput` не пуст, причина — `the project check already failed on the base commit before the swarm, the failures may not be related to the task; check output on the base:\n<хвост>`.
- `gui` `SettingsAPI.Load`: на `ProjectsError` `Toolchain = Summary`.

## Risks / Trade-offs

- Планировщик ошибся с подпроектом → гейт подпроекта не покрывает задачу. Выбор виден в команде гейта на экране прогона. Судья видит дифф и задачу.
- `git ls-tree -r` в большом репозитории при каждом ходе чата → десятки и сотни миллисекунд. Это только когда в корне нет манифеста.
- Тесты, подходящие под `**/tests/**` (`python`), замораживаются и в Go-подпроекте → кандидату нельзя править существующие файлы в каталогах `tests`. Новые файлы писать можно.
- Каталог подпроекта удалён кандидатом → команда терминала не стартует (`start`), гейт красный. Обычный исход кандидата.
