# bench Specification

## Purpose
TBD - created by archiving change add-fibe-bench. Update Purpose after archive.

## Requirements

### Requirement: Набор задач бенча
Набор задач SHALL читаться из JSONL: одна задача на строку, пустые строки пропускаются, незнакомые поля игнорируются. Поля задачи: `id`, `commit`, `base`, `msg`, `tests`, `srcs`, `pkgs`, `red`, `failing`, `fix_lines`. Набор с недопустимой задачей (требование «Проверка задачи бенча») или с повтором `id` SHALL отвергаться целиком, ошибка SHALL называть номер строки.

#### Scenario: Корректный набор
- **WHEN** файл содержит две задачи формата `mine-tasks.sh` (первая — `red = test` с двумя именами в `failing`, вторая — `red = build` с пустым `failing`) и пустую строку между ними
- **THEN** загрузка MUST вернуть две задачи в порядке файла: у первой `red = test` и два имени в `failing`, у второй `red = build` и пустой `failing`, у обеих заполнены `id`, `commit`, `base`, `tests` и `pkgs`

#### Scenario: Повтор идентификатора
- **WHEN** две строки набора содержат один и тот же `id`
- **THEN** загрузка MUST вернуть ошибку с номером второй строки

#### Scenario: Битая строка
- **WHEN** третья строка набора — не JSON
- **THEN** загрузка MUST вернуть ошибку с номером строки 3

### Requirement: Проверка задачи бенча
Задача SHALL отвергаться, если: `id` не проходит `run.ValidateTaskID`; `commit` или `base` — не 7–40 строчных шестнадцатеричных символов; `tests` или `pkgs` пусты; путь из `tests` абсолютный, не очищен (`filepath.Clean`) или содержит компонент `..`; пакет из `pkgs` не начинается с `./` или содержит символ вне `[A-Za-z0-9_./-]`, или компонент `..`; `red` — не `test` и не `build`.

#### Scenario: Пакет с командой оболочки
- **WHEN** у задачи `pkgs = ["./x; rm -rf ~"]`
- **THEN** загрузка набора MUST вернуть ошибку, называющую пакет

#### Scenario: Тест вне репозитория
- **WHEN** у задачи `tests = ["../outside_test.go"]`
- **THEN** загрузка набора MUST вернуть ошибку, называющую путь

#### Scenario: Пакеты с многоточием
- **WHEN** у задачи `pkgs = ["./...", "./internal/x/..."]`
- **THEN** задача MUST приниматься

### Requirement: Текст задачи бенча
Текст задачи SHALL содержать: строку «A task in a Go repository: fix the code so that the tests pass.»; `msg` без строк `Co-Authored-By:` и `Signed-off-by:` (без учёта регистра); строку «Currently failing:» с `failing` через запятую, а при `red = build` — «the package does not build: the tests refer to something the code does not have yet»; пакеты; команду гейта; запрет правки `*_test.go` и `testdata`.

#### Scenario: Трейлеры убраны
- **WHEN** `msg` задачи оканчивается строкой `Co-Authored-By: X <x@y>`
- **THEN** текст задачи MUST содержать первую строку `msg` и MUST NOT содержать `Co-Authored-By`

#### Scenario: Задача на сборку
- **WHEN** у задачи `red = build` и `failing = ["TestStale"]`
- **THEN** текст MUST содержать «the package does not build» и MUST NOT содержать `TestStale`

### Requirement: Гейт задачи бенча
Команда гейта задачи SHALL быть `go build ./... && go vet <pkgs> && go test -count=1 <pkgs>`, где `<pkgs>` — пакеты задачи через пробел в порядке набора. Срок гейта задаёт `--gate-timeout`, а не флаг `go test -timeout`.

#### Scenario: Два пакета
- **WHEN** у задачи `pkgs = ["./a", "./b"]`
- **THEN** гейт MUST быть `go build ./... && go vet ./a ./b && go test -count=1 ./a ./b`

### Requirement: Снимок задачи без истории
Перед прогоном задачи бенч SHALL создать в каталоге задачи новый git-репозиторий с одним коммитом. Его дерево — дерево `base` исходного репозитория, поверх которого записаны файлы `tests` из коммита `commit`. В снимке SHALL NOT быть других коммитов, веток кроме текущей, тегов, удалённых репозиториев и reflog исходного репозитория. Исходный репозиторий SHALL NOT изменяться.

#### Scenario: Будущего коммита нет
- **WHEN** снимок задачи построен по `base` и `commit` учебного репозитория, где после `commit` есть ещё коммит и ветка `dev`
- **THEN** `git rev-list --all --count` в снимке MUST вернуть 1, а `git branch -a` MUST показать одну ветку

#### Scenario: Тесты из коммита задачи, код из базы
- **WHEN** `commit` меняет `x.go` и `x_test.go`, а в `tests` задачи — только `x_test.go`
- **THEN** `x_test.go` в снимке MUST совпадать с версией из `commit`, а `x.go` — с версией из `base`

#### Scenario: Исходный репозиторий не тронут
- **WHEN** снимок построен в каталоге вне исходного репозитория
- **THEN** `git for-each-ref` и `git status --porcelain` исходного репозитория MUST совпадать с состоянием до построения

#### Scenario: Тест удалён в коммите задачи
- **WHEN** путь из `tests` отсутствует в `commit`
- **THEN** подготовка задачи MUST вернуть ошибку, называющую путь, и задача MUST записаться в результаты как ошибочная

#### Scenario: Коммита нет в репозитории
- **WHEN** `base` задачи отсутствует в исходном репозитории
- **THEN** задача MUST записаться в результаты как ошибочная с ошибкой, называющей коммит, и бенч MUST перейти к следующей задаче

### Requirement: Прогон задачи бенча
Каждая задача SHALL прогоняться через `RunTask` движка в своём снимке с: `TaskID = id`, классом `bugfix`, режимом `red_green`, гейтом задачи, `FrozenTests = tests`, `BaseRef = HEAD`, `IsolatedSnapshot = true`, `ExecutorOverride` из `--executor`, ползунком и `N` бенча, без корней скиллов. При ползунке не `cheap` — `ForceProbes = true`.

#### Scenario: Параметры прогона
- **WHEN** бенч с `--executor native` прогоняет задачу `a1b2c3d4` с `tests = ["p/x_test.go"]` и `pkgs = ["./p"]` на стабе движка
- **THEN** стаб MUST получить `RunSpec` с `TaskID = a1b2c3d4`, `Class = bugfix`, `GateMode = red_green`, `FrozenTests = [p/x_test.go]`, `IsolatedSnapshot = true`, `ExecutorOverride = native`, `ForceProbes = true`, `SkillRoots = nil` и `RepoRoot` внутри каталога бенча

#### Scenario: Задачи по порядку
- **WHEN** в наборе задачи `t1`, `t2`, `t3`
- **THEN** движок MUST вызываться последовательно в порядке `t1`, `t2`, `t3`

### Requirement: Бенч не пишет журнал
Движок бенча SHALL создаваться без журнала: прогоны бенча SHALL NOT добавлять строк в журнал прогонов (`FIBE_JOURNAL` или журнал по умолчанию).

#### Scenario: Журнал не создан
- **WHEN** `fibe bench --cheap` с `FIBE_JOURNAL` на несуществующий файл прогнал задачу учебного репозитория на настоящем движке со стабами исполнителя и стенда, и кандидат стал зелёным
- **THEN** файл журнала MUST NOT появиться, а `bench.json` MUST содержать задачу с `green = 1`

### Requirement: Переопределение исполнителя локального профиля
`RunSpec.ExecutorOverride` SHALL задавать исполнитель локального профиля прогона: пусто — исполнитель профиля; `cli` или `native` — этот исполнитель у кандидатов локальной полосы, repair, `test_author` и критика. Платный профиль SHALL NOT меняться. Иное значение SHALL отвергаться до опроса стенда, git и журнала.

#### Scenario: Нативный исполнитель поверх cli-профиля
- **WHEN** локальный профиль без поля `executor` и `RunTask` с `ExecutorOverride = native` на стабе исполнителя
- **THEN** все запросы кандидатов локальной полосы MUST идти с профилем `Executor = native`, а `report.json` MUST содержать `local_executor = native`

#### Scenario: Неизвестный исполнитель
- **WHEN** `RunTask` с `ExecutorOverride = gpt`
- **THEN** вызов MUST вернуть ошибку, называющую значение, без вызова стенда и исполнителя

### Requirement: Результат задачи бенча
По каждой задаче SHALL записываться: `id`, `status` отчёта, `error` (ошибка подготовки или `RunTask`), `run_dir`, число кандидатов локальной полосы, зелёных среди них (гейт пройден, нет DQ), дисквалифицированных, по таймауту, длительности кандидатов в секундах, вердикт судьи (синтетический вердикт с `unjudged` — не вердикт; при взятом платном кандидате роя вердикт — `all_incomplete`, если судья отклонил локальных, иначе пусто), признак «судья принял» (`winner` с `winner_index > 0`), `probes_total`, `probes_passed` (как в журнале), `wall_sec`, `paid_calls`, локальные токены.

#### Scenario: Задача с двумя зелёными
- **WHEN** отчёт задачи содержит три кандидата локальной полосы (два зелёных, один `DQ_TEST_TAMPERED`), вердикт `winner` с `winner_index = 2` и четыре зонда, из которых победитель прошёл три
- **THEN** результат MUST содержать `candidates = 3`, `green = 2`, `dq = 1`, `judge_verdict = winner`, `judge_accepted = true`, `probes_total = 4`, `probes_passed = 3`

#### Scenario: Вердикт без судьи
- **WHEN** отчёт `--cheap` содержит синтетический вердикт `winner` с `unjudged = true`
- **THEN** результат MUST содержать пустой `judge_verdict` и `judge_accepted = false`, а сводка — `judged = 0` без `judge_accept_rate`

#### Scenario: Платный кандидат не считается
- **WHEN** отчёт содержит два кандидата локальной полосы и одного платной (`--quality`)
- **THEN** результат MUST содержать `candidates = 2`

#### Scenario: Взят платный кандидат роя
- **WHEN** в отчёте победитель — платный кандидат роя, а `paid_pick` — `judge_rejected`, `no_green` или `not_judged`
- **THEN** `judge_accepted` MUST быть `false`, а `judge_verdict` MUST быть `all_incomplete` для `judge_rejected` и пустым для остальных

### Requirement: Ошибка задачи не останавливает бенч
Ошибка подготовки снимка или `RunTask` одной задачи SHALL записываться в её результат (`error`), и бенч SHALL переходить к следующей задаче, кроме ошибки опроса локального стенда при неотменённом контексте (требование «Недоступный стенд останавливает бенч»). Задача, у которой `RunTask` вернул отчёт без ошибки, SHALL NOT считаться ошибочной при любом статусе (`NEEDS_HUMAN`, `JUDGE_UNAVAILABLE`). Прерывание по сигналу SHALL останавливать бенч: прерванная задача записывается со статусом `INTERRUPTED`, оставшиеся не запускаются, `bench.json` сохраняется с `interrupted = true`. Ошибка прерванной задачи, являющаяся отменой контекста, SHALL записываться как `run interrupted: context canceled`, а не называть шаг, на котором отмена застала задачу.

#### Scenario: RED не подтвердился
- **WHEN** движок вернул ошибку по задаче `t2` из трёх
- **THEN** `t3` MUST прогоняться, а результат `t2` MUST содержать текст ошибки

#### Scenario: Прерывание на второй задаче
- **WHEN** контекст отменён во время прогона второй задачи из трёх
- **THEN** третья задача MUST NOT запускаться, а `bench.json` MUST содержать две задачи и `interrupted = true`

#### Scenario: Ошибка прерванной задачи
- **WHEN** контекст отменён во время второй задачи, и движок вернул по ней ошибку `git add of task snapshot: context canceled`, оборачивающую `context.Canceled`
- **THEN** поле `error` второй задачи MUST быть `run interrupted: context canceled`, её статус MUST быть `INTERRUPTED`, а `bench.json` MUST иметь `interrupted = true` и `stand_unavailable = false`

#### Scenario: Ошибка не про отмену при отменённом контексте
- **WHEN** контекст отменён во время второй задачи, а движок вернул по ней ошибку `RED was not confirmed`, не оборачивающую отмену
- **THEN** поле `error` второй задачи MUST быть `RED was not confirmed`, а её статус — `INTERRUPTED`

#### Scenario: Задача без ошибки при отменённом контексте
- **WHEN** контекст отменён во время второй задачи, а движок вернул по ней отчёт без ошибки
- **THEN** поле `error` второй задачи MUST быть пустым, а её статус — `INTERRUPTED`

### Requirement: Сводка бенча
Сводка SHALL считаться по задачам без `error`: `pass@1` — зелёные / кандидаты локальной полосы; `pass@N` — задачи с зелёным / задачи; `judge_accept_rate` — принятые судьёй / задачи с вердиктом (без вердиктов — нет значения); `probe_completeness` — сумма `probes_passed` / сумма `probes_total` (без зондов — нет значения); медианы `wall_sec` задачи и длительности кандидата; число ошибок; суммы DQ, таймаутов, платных вызовов. Нулевой знаменатель любой доли и пустой набор для медианы — нет значения.

#### Scenario: Метрики по трём задачам
- **WHEN** три задачи без ошибок: кандидаты 3/3/3, зелёных 2/0/1, вердикты `winner`/`all_incomplete`/нет, зонды 4 из 4 / нет / 1 из 2, `wall_sec` 10/30/20
- **THEN** сводка MUST содержать `pass@1 = 3/9`, `pass@N = 2/3`, `judge_accept_rate = 1/2`, `probe_completeness = 5/6`, `median_task_sec = 20`

#### Scenario: Ошибочная задача вне метрик
- **WHEN** одна задача из трёх с `error`
- **THEN** `pass@N` MUST считаться по двум задачам, а `errors = 1`

#### Scenario: Прогон без судьи
- **WHEN** ни у одной задачи нет вердикта судьи
- **THEN** `judge_accept_rate` MUST отсутствовать в `bench.json`

#### Scenario: Все задачи с ошибкой
- **WHEN** обе задачи набора завершились с `error`
- **THEN** сводка MUST содержать `errors = 2`, `tasks = 0`, и `pass_at_1`, `pass_at_n`, `median_task_sec` MUST отсутствовать

#### Scenario: Судья недоступен
- **WHEN** отчёт задачи без ошибки имеет статус `JUDGE_UNAVAILABLE` и один зелёный кандидат из трёх
- **THEN** задача MUST входить в `pass@1` и `pass@N`, MUST NOT входить в знаменатель `judge_accept_rate`, а `errors` MUST быть 0

### Requirement: Файл результатов бенча
`bench.json` SHALL лежать в корне каталога бенча и содержать: `executor`, `slider`, `n`, путь набора задач, путь исходного репозитория, `started_at`, `interrupted`, `stand_unavailable`, результаты задач в порядке прогона, сводку. Файл SHALL перезаписываться атомарно после каждой задачи. Каталог бенча SHALL быть новым или пустым, иначе бенч SHALL отказать до первой задачи.

#### Scenario: Промежуточное сохранение
- **WHEN** первая из двух задач завершена, вторая идёт
- **THEN** `bench.json` MUST разбираться как JSON и содержать одну задачу

#### Scenario: Непустой каталог
- **WHEN** `--out` указывает на каталог с файлом
- **THEN** `fibe bench` MUST завершиться с кодом 2 без вызова движка

#### Scenario: Признак остановки всегда в файле
- **WHEN** бенч из одной задачи завершён без ошибок
- **THEN** `bench.json` MUST содержать `"stand_unavailable": false`

#### Scenario: Файл без признака
- **WHEN** читается `bench.json` без поля `stand_unavailable`
- **THEN** чтение MUST завершиться без ошибки, а признак MUST считаться ложным

### Requirement: Сравнение с эталоном
Сравнение SHALL идти по задачам, общим для эталона и текущего результата: обе сводки, включая `errors`, пересчитываются по ним; задачи только одной стороны перечисляются. Нет общих задач или разный ползунок — ошибка сравнения. Итог `no regression` — ни одна проверка порогов не показала просадки.

#### Scenario: Разные наборы задач
- **WHEN** эталон содержит `t1`, `t2`, текущий — `t2`, `t3`
- **THEN** сравнение MUST идти только по `t2` и называть `t1` (только эталон) и `t3` (только текущий)

#### Scenario: Разный ползунок
- **WHEN** эталон прогнан с `balanced`, текущий — с `cheap`
- **THEN** сравнение MUST вернуть ошибку, называющую оба ползунка

#### Scenario: Нет общих задач
- **WHEN** эталон содержит только `t1`, текущий — только `t2`
- **THEN** сравнение MUST вернуть ошибку `no common tasks`

### Requirement: Пороги сравнения
Проверки сравнения SHALL быть: `pass@1`, `pass@N`, `judge_accept_rate`, `probe_completeness` — не ниже эталона; `median_task_sec` — не больше эталона × 1,25; `errors` — не больше эталона. Проверка без значения хотя бы с одной стороны SHALL иметь статус `no_data` и не влиять на итог.

#### Scenario: Просадка pass@1
- **WHEN** у эталона `pass@1 = 0.5`, у текущего `0.4`, остальные метрики равны
- **THEN** проверка `pass@1` MUST не пройти, итог MUST быть `regression`

#### Scenario: Время в пределах допуска
- **WHEN** медианное время задачи эталона 100 с, текущего 120 с, остальные метрики равны
- **THEN** итог MUST быть `no regression`

#### Scenario: Время сверх допуска
- **WHEN** медианное время задачи эталона 100 с, текущего 130 с, остальные метрики равны
- **THEN** проверка `median_task_sec` MUST показать просадку

#### Scenario: Нет данных судьи с одной стороны
- **WHEN** у эталона `judge_accept_rate = 1`, а у текущего значения нет, остальные метрики равны
- **THEN** проверка `judge_accept_rate` MUST иметь статус `no_data`, а итог MUST быть `no regression`

### Requirement: Команда `fibe bench`
`fibe bench --tasks <jsonl> --repo <git> [--executor cli|native] [--out <каталог>] [--only <id,…>] [--n N] [--cheap|--balanced|--quality] [--timeout <мин>] [--gate-timeout <мин>] [--baseline <bench.json>] [--json]` SHALL прогонять набор. `--tasks` и `--repo` обязательны. Неизвестный `id` в `--only`, `--executor` не `cli` и не `native`, отрицательные `--n`, `--timeout`, `--gate-timeout` SHALL быть ошибкой использования.

#### Scenario: Без набора задач
- **WHEN** `fibe bench --repo r` без `--tasks`
- **THEN** команда MUST завершиться с кодом 2

#### Scenario: Отбор задач
- **WHEN** `fibe bench … --only t2` по набору `t1`, `t2`, `t3`
- **THEN** движок MUST вызваться только для `t2`

#### Scenario: Лишний позиционный аргумент
- **WHEN** `fibe bench --tasks t.jsonl --repo r stray --cheap`
- **THEN** команда MUST завершиться с кодом 2, назвав `stray`, без вызова движка

#### Scenario: Неизвестная задача в отборе
- **WHEN** `fibe bench … --only zz` и задачи `zz` в наборе нет
- **THEN** команда MUST завершиться с кодом 2, назвав `zz`, без вызова движка

### Requirement: Значения по умолчанию `fibe bench`
Без флагов `fibe bench` SHALL брать: исполнитель профиля (без переопределения), ползунок `balanced`, `--n 0` (по ползунку, как у `fibe run`), `--timeout 20` минут на кандидата, `--out .fibe/bench/<исполнитель>-<ГГГГММДД-ЧЧММСС>` (без `--executor` — `profile`).

#### Scenario: Прогон по умолчанию
- **WHEN** `fibe bench --tasks t.jsonl --repo r` на стабе движка
- **THEN** стаб MUST получить `RunSpec` с `Slider = balanced`, `N = 0`, `AgentTimeout = 20m` и пустым `ExecutorOverride`, а каталог бенча MUST начинаться с `.fibe/bench/profile-`

#### Scenario: Каталог по умолчанию на настоящем движке
- **WHEN** `fibe bench --cheap` без `--out` прогнал задачу учебного репозитория на настоящем движке со стабами исполнителя и стенда
- **THEN** задача MUST пройти без ошибки, а `src_repo` и `run_dir` в `bench.json` MUST быть абсолютными путями

### Requirement: Конфиг `fibe bench`
Конфиг SHALL загружаться из глобального слоя и `.fibe/profiles.yaml` текущего каталога, после разбора флагов. Сбой загрузки SHALL завершать `fibe bench` с кодом 1 до вызова движка. `fibe bench compare` SHALL NOT читать конфиг.

#### Scenario: Битый глобальный конфиг
- **WHEN** глобальный `profiles.yaml` не разбирается, и запущен `fibe bench --tasks t.jsonl --repo r`
- **THEN** команда MUST завершиться с кодом 1, назвав конфиг, без вызова движка

#### Scenario: Сравнение без конфига
- **WHEN** глобальный `profiles.yaml` не разбирается, и запущен `fibe bench compare a.json a.json`
- **THEN** команда MUST завершиться с кодом 0 с пустым `stderr`

### Requirement: Вывод и коды выхода `fibe bench`
По каждой задаче в `stderr` SHALL печататься строка с номером, `id`, статусом, зелёными из кандидатов, вердиктом и временем. В конце в `stdout` — сводка, а с эталоном — таблица проверок и итог; с `--json` — содержимое `bench.json` (с `comparison`, если был эталон). Коды выхода: 0 — бенч прошёл (с эталоном — без просадки); 4 — просадка; 1 — сбой бенча, в том числе остановка из-за недоступного стенда; 2 — ошибка использования; 130 — прерывание. При прерывании и при остановке из-за недоступного стенда сводка, таблица проверок и JSON в `stdout` SHALL NOT печататься.

#### Scenario: Просадка даёт код 4
- **WHEN** `fibe bench … --baseline b.json`, и сравнение показало просадку
- **THEN** команда MUST завершиться с кодом 4

#### Scenario: Ошибки задач не меняют код
- **WHEN** бенч без эталона завершил все задачи, одна из них с ошибкой, не связанной с опросом стенда
- **THEN** команда MUST завершиться с кодом 0

### Requirement: Эталон проверяется до прогона
`--baseline` SHALL читаться до первой задачи. Нечитаемый или неразбираемый файл и эталон с другим ползунком SHALL завершать `fibe bench` с кодом 1 до вызова движка; ошибка SHALL называть путь эталона или оба ползунка.

#### Scenario: Эталона нет
- **WHEN** `fibe bench … --baseline missing.json`, и файла нет
- **THEN** команда MUST завершиться с кодом 1, назвав `missing.json`, без вызова движка

#### Scenario: Эталон с другим ползунком
- **WHEN** `fibe bench … --cheap --baseline b.json`, а `b.json` прогнан с `balanced`
- **THEN** команда MUST завершиться с кодом 1 без вызова движка

### Requirement: Сравнение без прогона (`fibe bench compare`)
`fibe bench compare <baseline.json> <current.json> [--json]` SHALL сравнивать два файла результатов без вызова движка. Вывод и коды выхода — как у сравнения в `fibe bench`. Нечитаемый или неразбираемый файл — код 1 с путём файла.

#### Scenario: Сравнение двух файлов
- **WHEN** `fibe bench compare a.json b.json`, и у `b.json` `pass@1` ниже
- **THEN** команда MUST вывести проверку `pass@1` как не пройденную и завершиться с кодом 4

#### Scenario: `--json` после файлов
- **WHEN** `fibe bench compare a.json b.json --json`, и у `b.json` `pass@1` ниже
- **THEN** `stdout` MUST быть JSON сравнения, а код выхода MUST быть 4

#### Scenario: Лишний файл
- **WHEN** `fibe bench compare a.json a.json c.json`
- **THEN** команда MUST завершиться с кодом 2, назвав `c.json`

#### Scenario: Битый файл
- **WHEN** `a.json` не является JSON
- **THEN** команда MUST завершиться с кодом 1, назвав `a.json`

### Requirement: Недоступный стенд останавливает бенч
Если `RunTask` задачи вернул ошибку опроса локального стенда (`run.ErrStandUnavailable`) и контекст не отменён, бенч SHALL записать задачу с этой ошибкой, не запускать оставшиеся задачи и сохранить `bench.json` с `stand_unavailable = true`. Команда `fibe bench` SHALL в этом случае завершиться с кодом 1, не сравнивая с эталоном, и SHALL назвать в `stderr` задачу остановки, её номер среди отобранных задач и список для повторного прогона — отобранные задачи начиная с неё, в порядке прогона.

#### Scenario: Стенд пропал на второй задаче
- **WHEN** движок вернул по задаче `t2` из трёх ошибку, оборачивающую `run.ErrStandUnavailable`
- **THEN** `t3` MUST NOT запускаться, `bench.json` MUST содержать две задачи, `stand_unavailable = true` и `interrupted = false`, а результат `t2` MUST содержать текст ошибки и пустой статус

#### Scenario: Обычная ошибка задачи
- **WHEN** движок вернул по задаче `t2` из трёх ошибку, не связанную со стендом
- **THEN** `t3` MUST прогоняться, а `bench.json` MUST иметь `stand_unavailable = false`

#### Scenario: Сигнал важнее стенда
- **WHEN** контекст отменён во время задачи `t2`, и движок вернул по ней ошибку, оборачивающую `run.ErrStandUnavailable`
- **THEN** `bench.json` MUST иметь `interrupted = true` и `stand_unavailable = false`

#### Scenario: Код выхода и сообщение
- **WHEN** `fibe bench` прогоняет задачи `t1`, `t2`, `t3`, `t1` завершилась без ошибки, а по `t2` движок вернул ошибку недоступного стенда
- **THEN** команда MUST завершиться с кодом 1, а `stderr` MUST содержать строку `fibe bench: model server unavailable: stopped at task t2 (2 of 3); rerun with --only t2,t3`

#### Scenario: Сводка и сравнение при остановке
- **WHEN** тот же прогон запущен с `--baseline` (эталон с тем же ползунком и задачей `t1`) и `--json`
- **THEN** `stdout` MUST быть пуст, а `bench.json` MUST NOT содержать `comparison`

#### Scenario: Стенд пропал на последней задаче
- **WHEN** `fibe bench` прогоняет задачи `t1`, `t2`, и по `t2` движок вернул ошибку недоступного стенда
- **THEN** команда MUST завершиться с кодом 1, а `stderr` MUST содержать `stopped at task t2 (2 of 2); rerun with --only t2`
