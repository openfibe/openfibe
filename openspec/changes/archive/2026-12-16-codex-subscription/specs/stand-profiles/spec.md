# Spec Delta

## MODIFIED Requirements

### Requirement: Диагностика стенда и гейта (`fibe doctor`)
Команда `fibe doctor` SHALL проверять доступность локального стенда, выводить активный `model_id`, проверять наличие `git`, программ назначенных ролей (`claude`, `codex`) и программы набора инструментов проекта, запускаемость команды гейта и выводить набор проекта с источником либо причину, почему набора нет. С флагом `--cheap` отсутствие `claude` SHALL NOT быть отказом, если профиль `default_local` использует встроенный исполнитель (`native`, явно или по умолчанию). Без `--cheap` оно SHALL NOT быть отказом, если при таком локальном профиле действующие платный профиль, планировщик, судья и ревьюеры `balanced` и `quality` заданы и ни один не запускает `claude`. `codex` SHALL проверяться без `--cheap`, если его запускает хоть один из них.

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
- **WHEN** ни действующий платный профиль, ни планировщик, судья и ревьюеры `balanced` и `quality` не имеют вида `codex_sub`, даже если такой профиль описан или ведёт диалог
- **THEN** отчёт MUST NOT содержать проверку `cli:codex`

#### Scenario: codex и режим cheap
- **WHEN** `modes.cheap.planner` — профиль `codex_sub`, и запущен `fibe doctor --cheap`
- **THEN** отчёт MUST NOT содержать проверку `cli:codex`: `fibe run --cheap` планировщика не вызывает

### Requirement: Поле профиля `executor`
Профиль SHALL принимать поле `executor` со значениями `native` и `cli`. Пустое поле SHALL значить `native` у профиля `kind: local_stand` без поля `program` и `cli` у остальных, кроме `api` и `codex_sub`. Любое значение у `codex_sub` SHALL давать ошибку загрузки: исполнитель у него один. Иное значение и `native` при `kind`, отличном от `local_stand`, SHALL давать ошибку загрузки конфига с именем профиля.

#### Scenario: Нативный локальный профиль
- **WHEN** профиль `basalt` с `kind: local_stand` задаёт `executor: native`
- **THEN** загрузка MUST пройти, а `Profile.Executor` MUST быть `native`

#### Scenario: Локальный профиль без поля
- **WHEN** профиль с `kind: local_stand` не задаёт ни `executor`, ни `program`
- **THEN** его исполнителем MUST быть `native`, а поле профиля MUST остаться пустым

#### Scenario: Локальный профиль на cli
- **WHEN** профиль с `kind: local_stand` задаёт `executor: cli`
- **THEN** его исполнителем MUST быть `cli`

#### Scenario: Локальный профиль со своей программой
- **WHEN** профиль с `kind: local_stand` задаёт `program` и не задаёт `executor`
- **THEN** его исполнителем MUST быть `cli`

#### Scenario: Подписочный профиль без поля
- **WHEN** профиль с `kind: claude_sub` не задаёт `executor`
- **THEN** его исполнителем MUST быть `cli`

#### Scenario: Неизвестный исполнитель
- **WHEN** профиль `basalt` задаёт `executor: llama`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `executor`

#### Scenario: Нативный подписочный профиль
- **WHEN** профиль `claude-sonnet` с `kind: claude_sub` задаёт `executor: native`
- **THEN** загрузка MUST вернуть ошибку, содержащую `claude-sonnet`

#### Scenario: Исполнитель у профиля ChatGPT
- **WHEN** профиль `gpt` с `kind: codex_sub` задаёт `executor: cli` или `executor: native`
- **THEN** загрузка MUST вернуть ошибку, содержащую `gpt` и `executor`

### Requirement: Полоса профиля соответствует виду
Профиль, который тратит подписку пользователя, — любой `kind`, кроме `local_stand`, `api` и кроме `cli_template` с заданной `program`, имя файла которой не `claude` (без учёта регистра), — SHALL быть в платной полосе: `lane: free` у него SHALL давать ошибку загрузки конфига с именем профиля. Незаданная полоса SHALL считаться `free` у `local_stand` и `paid` у остальных. Значение `lane`, отличное от `free` и `paid`, SHALL давать ошибку загрузки с именем профиля.

#### Scenario: Подписочный профиль объявлен бесплатным
- **WHEN** профиль `sonnet` с `kind: claude_sub` задаёт `lane: free`
- **THEN** загрузка MUST вернуть ошибку, содержащую `sonnet` и `lane must be paid`

#### Scenario: Опечатка в виде профиля
- **WHEN** профиль `basalt` задаёт `kind: local-stand` и `lane: free`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `local-stand`

#### Scenario: Полоса не задана
- **WHEN** профили `basalt` (`kind: local_stand`) и `sonnet` (`kind: claude_sub`) не задают `lane`
- **THEN** загрузка MUST пройти, полоса `basalt` MUST быть `free`, а `sonnet` — `paid`

#### Scenario: Неизвестная полоса
- **WHEN** профиль `basalt` задаёт `lane: cheap`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `cheap`

#### Scenario: Своя программа
- **WHEN** профиль `own` с `kind: cli_template` и `program: /opt/agent` задаёт `lane: free`
- **THEN** загрузка MUST пройти, а полоса профиля MUST остаться `free`

#### Scenario: Шаблон без своей программы
- **WHEN** профиль `own` с `kind: cli_template` без `program` задаёт `lane: free`
- **THEN** загрузка MUST вернуть ошибку, содержащую `own` и `lane must be paid`

#### Scenario: Своя программа — сам claude
- **WHEN** профиль `own` с `kind: cli_template` задаёт `lane: free` и `program: claude`, `program: /usr/local/bin/claude`, `program: ./claude` или `program: Claude`
- **THEN** загрузка MUST вернуть ошибку, содержащую `own` и `lane must be paid`

#### Scenario: Свой сервер по API
- **WHEN** профиль `ollama` с `kind: api`, `format: openai`, `base_url: http://127.0.0.1:11434/v1` и `model: qwen3` задаёт `lane: free`
- **THEN** загрузка MUST пройти, а полоса профиля MUST остаться `free`

#### Scenario: Профиль ChatGPT объявлен бесплатным
- **WHEN** профиль `gpt` с `kind: codex_sub` задаёт `lane: free`
- **THEN** загрузка MUST вернуть ошибку, содержащую `gpt` и `lane must be paid`

### Requirement: Поле профиля `images`
Профиль SHALL принимать необязательное поле `images: true|false`: принимает ли его модель картинки на вход. Значение, отличное от `true` и `false`, SHALL давать ошибку загрузки с именем профиля. Без поля профиль Claude (`kind: claude_sub` или `cli_template` с программой `claude`) и профили `codex_sub` и `api` SHALL считаться принимающими картинки, а `local_stand` — по требованию «Признак картинок стенда».

#### Scenario: Явный запрет
- **WHEN** профиль `glm` с `kind: api`, `base_url: https://api.z.ai/api/anthropic` и `model: glm-5` задаёт `images: false`
- **THEN** загрузка MUST пройти, и модель `glm` MUST считаться не принимающей картинки

#### Scenario: Неверное значение
- **WHEN** профиль `basalt` задаёт `images: maybe`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `images`

#### Scenario: Профиль ChatGPT
- **WHEN** профиль `gpt` с `kind: codex_sub` не задаёт `images`
- **THEN** модель `gpt` MUST считаться принимающей картинки

### Requirement: Поиск только там, где он есть
`web_search: true` у `local_stand`, у профиля формата `openai`, у `codex_sub` и у `cli_template` с программой не `claude` SHALL давать ошибку загрузки с именем профиля и `web_search`: таким моделям OpenFibe поиск сервиса не выдаёт.

#### Scenario: Поиск у стенда
- **WHEN** профиль `basalt` с `kind: local_stand` задаёт `web_search: true`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `web_search`

#### Scenario: Поиск у формата OpenAI
- **WHEN** профиль `ollama` с `kind: api` и `format: openai` задаёт `web_search: true`
- **THEN** загрузка MUST вернуть ошибку, содержащую `ollama` и `web_search`

#### Scenario: Поиск у профиля ChatGPT
- **WHEN** профиль `gpt` с `kind: codex_sub` задаёт `web_search: true`
- **THEN** загрузка MUST вернуть ошибку, содержащую `gpt` и `web_search`
