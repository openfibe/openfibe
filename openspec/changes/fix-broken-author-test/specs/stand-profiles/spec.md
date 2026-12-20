# Spec Delta

## MODIFIED Requirements

### Requirement: Диагностика стенда и гейта (`fibe doctor`)
Команда `fibe doctor` SHALL проверять доступность локального стенда, выводить активный `model_id`, проверять наличие `git`, программ назначенных ролей (`claude`, `codex`) и программы набора инструментов проекта, запускаемость команды гейта и выводить набор проекта с источником либо причину, почему набора нет. С флагом `--cheap` отсутствие `claude` SHALL NOT быть отказом, если профиль `default_local` использует встроенный исполнитель (`native`, явно или по умолчанию). Без `--cheap` оно SHALL NOT быть отказом, если при таком локальном профиле действующие платный профиль, планировщик, судья и ревьюеры `balanced` и `quality` заданы и ни они, ни назначенный автор тестов или его доступный резерв не запускают `claude`. `codex` SHALL проверяться без `--cheap`, если его запускает хоть один из них.

#### Scenario: Успешная диагностика
- **WHEN** пользователь запускает `fibe doctor` при поднятом стенде и установленных инструментах
- **THEN** команда SHALL вывести структурированный отчёт с активным `model_id`, текущим `optimal_jobs` и статусом каждого проверяемого компонента и завершиться с кодом `0`

#### Scenario: Гейт не уложился в срок
- **WHEN** `fibe doctor` запускает гейт, и тот не завершается сам до истечения срока гейта
- **THEN** группа процессов гейта MUST быть завершена, проверка `gate` MUST быть неуспешной (`FAIL`), её текст MUST называть истёкший срок и указывать, как его увеличить (флаг `--gate-timeout` либо ключ `gate_timeout_min`), а команда MUST завершиться с кодом `1`

#### Scenario: Красный гейт, завершившийся сам, — гейт запускается
- **WHEN** гейт в `fibe doctor` завершается сам до истечения срока с ненулевым кодом возврата
- **THEN** проверка `gate` MUST быть успешной (`OK`) с признаком `passed=false` и кодом возврата гейта в тексте — `fibe doctor` проверяет запускаемость гейта, а не его зелёность

#### Scenario: Срок гейта в тексте проверки
- **WHEN** гейт в `fibe doctor` завершается сам до истечения срока
- **THEN** текст проверки `gate` MUST содержать срок гейта, с которым он запускался

#### Scenario: Режим cheap без claude
- **WHEN** `claude` нет в `PATH`, `git` и `go` есть, профиль `default_local` использует `executor: native`, стенд доступен, и диагностика запущена с `--cheap`
- **THEN** проверка `cli:claude` MUST быть успешной (`OK`), её текст MUST содержать `not needed`, а отчёт в целом MUST быть успешным

#### Scenario: Режим cheap без claude и без поля executor
- **WHEN** `claude` нет в `PATH`, профиль `default_local` с `kind: local_stand` не задаёт ни `executor`, ни `program`, и диагностика запущена с `--cheap`
- **THEN** проверка `cli:claude` MUST быть успешной с текстом `not needed`

#### Scenario: Без флага claude обязателен
- **WHEN** `claude` нет в `PATH`, профиль `default_local` использует `executor: native`, платной роли не назначено либо её ведёт профиль Claude, и диагностика запущена без `--cheap`
- **THEN** проверка `cli:claude` MUST быть неуспешной (`FAIL`), её текст MUST содержать `not found in PATH`, режимы `fibe run` и `fibe bench` и подсказку `fibe doctor --cheap`, а отчёт MUST быть неуспешным

#### Scenario: Режим cheap с исполнителем cli
- **WHEN** `claude` нет в `PATH`, локальный профиль задаёт `executor: cli` либо локального профиля нет, и диагностика запущена с `--cheap`
- **THEN** проверка `cli:claude` MUST быть неуспешной (`FAIL`) с текстом `not found in PATH`, и текст MUST NOT содержать `--cheap`

#### Scenario: Режим cheap с установленным claude
- **WHEN** `claude` есть в `PATH`, и диагностика запущена с `--cheap`
- **THEN** проверка `cli:claude` MUST быть успешной, а её текст MUST быть путём к программе

#### Scenario: Режим cheap с песочницей
- **WHEN** `claude` нет в `PATH`, профиль `default_local` использует `executor: native`, в общем конфиге задана песочница, образа нет, и запущено `fibe doctor --cheap --sandbox`
- **THEN** проверка `cli:claude` MUST быть успешной с текстом `not needed`, а проверка `sandbox` MUST присутствовать и быть неуспешной

#### Scenario: Флаг команды
- **WHEN** `claude` нет в `PATH`, в конфиге репозитория профиль `default_local` использует `executor: native`, и запущено `fibe doctor --cheap`
- **THEN** строка проверки `cli:claude` в выводе MUST начинаться с `[OK]` и содержать `not needed`

#### Scenario: Набор проекта в диагностике
- **WHEN** в корне отслеживается только `package.json`, и запущен `fibe doctor`
- **THEN** отчёт MUST содержать проверку `toolchain` с текстом `node (manifest package.json)`, проверять наличие `npm` и MUST NOT требовать `go`

#### Scenario: Два манифеста в диагностике
- **WHEN** в корне отслеживаются `go.mod` и `package.json`, `toolchain` не задан, и запущен `fibe doctor`
- **THEN** проверка `toolchain` MUST быть неуспешной, а её текст MUST называть оба манифеста и подсказывать строку `toolchain: {name: go}`

#### Scenario: Диагностика вне репозитория
- **WHEN** `fibe doctor` запущен в каталоге вне рабочей копии git
- **THEN** отчёт MUST NOT содержать проверку `toolchain` и MUST проверять наличие `go`, как без набора

#### Scenario: Программа явного набора
- **WHEN** задан `toolchain: {name: custom, check: "make test", tests: ["t/**"]}`, и запущен `fibe doctor` в репозитории
- **THEN** отчёт MUST проверять наличие первого слова `check` — `make` — и MUST NOT требовать `go`

#### Scenario: Все платные роли на ChatGPT
- **WHEN** `claude` нет в `PATH`, `default_local` использует `executor: native`, все платные роли и ревьюеры режимов — профили `codex_sub`, `codex` установлен и вход через ChatGPT выполнен, и запущен `fibe doctor`
- **THEN** проверка `cli:claude` MUST быть успешной с текстом `not needed`, а проверка `cli:codex` MUST быть успешной

#### Scenario: Назначен codex без входа
- **WHEN** судья режима `balanced` — профиль `codex_sub`, `codex` установлен, а вход не выполнен
- **THEN** проверка `cli:codex` MUST быть неуспешной с текстом, содержащим `codex login`, без обращения к модели

#### Scenario: codex не назначен
- **WHEN** ни действующий платный профиль, ни планировщик, судья, ревьюеры, назначенный автор тестов и его доступный резерв для `balanced` и `quality` не имеют вида `codex_sub`, даже если такой профиль описан или ведёт диалог
- **THEN** отчёт MUST NOT содержать проверку `cli:codex`

#### Scenario: codex и режим cheap
- **WHEN** `modes.cheap.planner` — профиль `codex_sub`, и запущен `fibe doctor --cheap`
- **THEN** отчёт MUST NOT содержать проверку `cli:codex`: `fibe run --cheap` планировщика не вызывает

#### Scenario: Только автор тестов использует Codex
- **WHEN** `modes.balanced.test_author` называет профиль `codex_sub`, другие роли работают без Codex и запущен `fibe doctor`
- **THEN** диагностика MUST проверить `cli:codex` и наличие входа без обращения к модели

#### Scenario: Только резерв использует Claude
- **WHEN** у `quality` задан отдельный автор на Codex, только резервный оркестратор режима использует Claude, а `claude` отсутствует
- **THEN** `fibe doctor` MUST сообщить об отсутствии `claude`, а `fibe doctor --cheap` MUST NOT требовать его из-за этих ролей

#### Scenario: Оркестратор без участия в создании тестов
- **WHEN** `test_author` не задан ни в одном режиме и только `orchestrator` использует Codex
- **THEN** одна роль оркестратора MUST NOT добавлять проверку `cli:codex`

#### Scenario: Резерв недоступен для работы в рое
- **WHEN** задан отдельный автор, но в режиме отсутствует оркестратор либо его профиль имеет `kind: api`
- **THEN** `fibe doctor` MUST предупредить о недоступном резерве с указанием режима и причины, не отказывать в основной попытке только из-за отсутствия резерва
