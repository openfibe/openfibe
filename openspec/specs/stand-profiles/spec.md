# stand-profiles Specification

## Purpose
Определяет загрузку профилей моделей из слоёв конфигурации, автоматическое определение активной локальной модели стенда через `/v1/models`, выбор параллельности `optimal_jobs` и базовую диагностику `fibe doctor`.

## Requirements

### Requirement: Загрузка конфигурации слоями
Система SHALL загружать конфигурацию профилей и настроек в порядке `~/.config/fibe/` → `.fibe/` репозитория, где локальные значения репозитория переопределяют глобальные по ключу профиля, а ключи верхнего уровня (`default_local`, `default_paid`, `gate_cmd`, `gate_timeout_min`, `keep_probes`, `toolchain`) — заданным в слое репозитория значением.

#### Scenario: Локальный профиль переопределяет глобальный
- **WHEN** один и тот же профиль определён в `~/.config/fibe/profiles.yaml` и в `.fibe/profiles.yaml`
- **THEN** система MUST использовать значения из `.fibe/profiles.yaml`, сохраняя остальные профили из глобального конфига

#### Scenario: Несуществующий глобальный конфиг
- **WHEN** `~/.config/fibe/profiles.yaml` отсутствует, а `.fibe/profiles.yaml` присутствует и валиден
- **THEN** система SHALL успешно загрузить конфигурацию без ошибки

#### Scenario: Набор инструментов из слоя репозитория
- **WHEN** `toolchain` задан и в `~/.config/fibe/profiles.yaml`, и в `.fibe/profiles.yaml`
- **THEN** система MUST использовать `toolchain` из `.fibe/profiles.yaml` целиком, не смешивая поля двух слоёв

### Requirement: Автоопределение активной модели локального стенда
Перед запуском роя система SHALL определить активную модель через `GET /v1/models`. В выбранном профиле локального стенда приоритет имеет положительный `models[model_id].optimal_jobs`, затем положительный `optimal_jobs` стенда независимо от поля `model`, затем защитное значение 1. Смена модели MUST NOT требовать правки таблицы для использования лимита стенда.

#### Scenario: Известная модель активна на стенде
- **WHEN** `/v1/models` возвращает `model_id`, описанный в профиле с `optimal_jobs: 3`
- **THEN** планировщик слотов MUST выбрать эту модель как активную локальную и ограничить параллельность роя значением `3`

#### Scenario: Модель профиля без таблицы моделей
- **WHEN** у профиля `model: qwen/q` и `optimal_jobs: 3` без таблицы `models`, и `/v1/models` возвращает `qwen/q`
- **THEN** параллельность роя MUST быть `3`, и предупреждения MUST NOT быть

#### Scenario: Таблица моделей важнее профиля
- **WHEN** у профиля `optimal_jobs: 3`, в таблице `models` у `qwen/q` — `optimal_jobs: 2`, и `/v1/models` возвращает `qwen/q`
- **THEN** параллельность роя MUST быть `2`

#### Scenario: Неизвестная модель активна на стенде
- **WHEN** у стенда `optimal_jobs: 3`, после `qwen/q` активна отсутствующая в таблице `mistral/m`, а поле `model` по-прежнему равно `qwen/q`
- **THEN** следующий запуск MUST получить лимит 3 от стенда без предупреждения о защитном лимите и без изменения конфигурации

#### Scenario: Стенд без закреплённой модели
- **WHEN** в профиле задан только общий лимит 3, поле `model` отсутствует и новая модель не указана в таблице
- **THEN** при успешном опросе система MUST использовать 3 для этой модели

#### Scenario: Известно только семейство
- **WHEN** запись модели содержит семейство без собственного лимита и стенд задаёт 3
- **THEN** система MUST сохранить семейство модели и применить лимит стенда 3

#### Scenario: Модель и стенд без лимита
- **WHEN** ни активная модель, ни профиль стенда не задают положительного лимита
- **THEN** система MUST выбрать защитный лимит 1 и сообщить о нём с рекомендацией запустить `fibe doctor`

#### Scenario: Явная единица
- **WHEN** у модели явно задано 1 при общем лимите 3
- **THEN** система MUST использовать лимит модели 1 без предупреждения о защитном значении

#### Scenario: Стенд недоступен
- **WHEN** запрос к `/v1/models` завершается ошибкой сети или таймаутом
- **THEN** запуск роя MUST завершиться ошибкой до создания worktree и до расхода платных вызовов

#### Scenario: Ошибка опроса различима
- **WHEN** опрос стенда в `RunTask` или `PlanTask` вернул ошибку `model server http://127.0.0.1:8004 is unavailable: connection refused`, а контекст не отменён
- **THEN** вызов MUST вернуть ошибку без отчёта и плана, для которой `errors.Is(err, run.ErrStandUnavailable)` истинно, `errors.Is` с исходной ошибкой опроса истинно, а текст равен `query local model server: model server http://127.0.0.1:8004 is unavailable: connection refused`; агенты MUST NOT запускаться

#### Scenario: Прерывание во время опроса
- **WHEN** заглушка опроса стенда отменяет контекст и возвращает ошибку
- **THEN** `RunTask` и `PlanTask` MUST вернуть ошибку, для которой `errors.Is(err, context.Canceled)` истинно, а `errors.Is(err, run.ErrStandUnavailable)` ложно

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

### Requirement: Срок гейта `fibe doctor` совпадает со сроком гейта прогона
`fibe doctor` SHALL запускать гейт с тем же сроком, с каким его запустил бы `fibe run` в том же репозитории: значение флага `--gate-timeout <мин>` команды `fibe doctor`, если оно задано и больше нуля; иначе ключ `gate_timeout_min` конфигурации; иначе 5 минут.

#### Scenario: Срок по умолчанию
- **WHEN** `fibe doctor` запущен без `--gate-timeout`, а в конфигурации нет ключа `gate_timeout_min`
- **THEN** гейт MUST запускаться со сроком 5 минут

#### Scenario: Срок из конфигурации
- **WHEN** в конфигурации задан `gate_timeout_min: 10`, а `--gate-timeout` не передан
- **THEN** гейт MUST запускаться со сроком 10 минут

#### Scenario: Флаг важнее конфигурации
- **WHEN** в конфигурации задан `gate_timeout_min: 10`, а `fibe doctor` запущен с `--gate-timeout 3`
- **THEN** гейт MUST запускаться со сроком 3 минуты

#### Scenario: Отрицательный срок во флаге
- **WHEN** `fibe doctor` запущен с `--gate-timeout -1`
- **THEN** команда MUST завершиться с кодом `2` с сообщением, называющим флаг `--gate-timeout`, не запуская проверок

### Requirement: Срок гейта в конфигурации (`gate_timeout_min`)
Конфигурация SHALL принимать ключ верхнего уровня `gate_timeout_min` — срок гейта в минутах. Значение из `.fibe/profiles.yaml` репозитория переопределяет значение из `~/.config/fibe/profiles.yaml`; отсутствие ключа или `0` в слое означает «в этом слое не задан» и значение другого слоя не сбрасывает. Отрицательное значение — ошибка загрузки конфигурации.

#### Scenario: Слой репозитория переопределяет глобальный срок
- **WHEN** `gate_timeout_min: 8` задан в `~/.config/fibe/profiles.yaml`, а `gate_timeout_min: 12` — в `.fibe/profiles.yaml`
- **THEN** загруженная конфигурация MUST содержать срок гейта 12 минут

#### Scenario: Ключ только в глобальном слое
- **WHEN** `gate_timeout_min: 8` задан в `~/.config/fibe/profiles.yaml`, а в `.fibe/profiles.yaml` ключа нет
- **THEN** загруженная конфигурация MUST содержать срок гейта 8 минут

#### Scenario: Ноль в слое репозитория не сбрасывает глобальный срок
- **WHEN** `gate_timeout_min: 8` задан в `~/.config/fibe/profiles.yaml`, а `gate_timeout_min: 0` — в `.fibe/profiles.yaml`
- **THEN** загруженная конфигурация MUST содержать срок гейта 8 минут

#### Scenario: Отрицательный срок в конфигурации
- **WHEN** любой слой конфигурации содержит `gate_timeout_min: -5`
- **THEN** загрузка конфигурации MUST завершиться ошибкой, называющей ключ `gate_timeout_min` и файл слоя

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

### Requirement: Локальный профиль по умолчанию бесплатный
Загрузка конфига SHALL завершаться ошибкой, если после слияния слоёв `default_local` называет профиль платной полосы: прогон отправил бы ему весь рой, минуя бюджет платных вызовов.

#### Scenario: Репозиторий назначает платный профиль локальным
- **WHEN** общий конфиг задаёт платный профиль `sonnet`, а `.fibe/profiles.yaml` репозитория — `default_local: sonnet`
- **THEN** загрузка MUST вернуть ошибку, содержащую `default_local` и `sonnet`

#### Scenario: Платный сервер с локальным API
- **WHEN** профиль `remote` с `kind: local_stand` задаёт `lane: paid`, а `default_local` называет другой, бесплатный профиль
- **THEN** загрузка MUST пройти

#### Scenario: Платный сервер назначен локальным
- **WHEN** профиль `remote` с `kind: local_stand` задаёт `lane: paid`, и `default_local` — `remote`
- **THEN** загрузка MUST вернуть ошибку, содержащую `default_local`, `remote` и `paid`

#### Scenario: Профиля нет
- **WHEN** `default_local` называет профиль, которого нет ни в одном слое
- **THEN** загрузка MUST пройти

### Requirement: Адрес стенда без учётных данных
Загрузка конфига SHALL завершаться ошибкой с именем профиля, если его `base_url` содержит имя пользователя или пароль либо он не является адресом `http` или `https` с хостом. Ни адрес, ни его части в сообщение SHALL NOT попадать.

#### Scenario: Пароль в адресе
- **WHEN** профиль `basalt` задаёт `base_url: http://user:s3cret@stand:8004`, с исполнителем `cli` или `native`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `base_url` и не содержащую `s3cret`

#### Scenario: Только имя или только пароль в адресе
- **WHEN** профиль `basalt` задаёт `base_url: http://tok3n@stand:8004` или `base_url: https://:tok3n@stand`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `base_url` и не содержащую `tok3n`

#### Scenario: Адрес не разбирается
- **WHEN** профиль `basalt` задаёт `base_url: user:s3cret@stand:8004`, `base_url: stand:8004`, `base_url: ftp://stand/`, `base_url: http:///path` или строку из одних пробелов
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `base_url` и не содержащую ни `s3cret`, ни `stand`

#### Scenario: Обычный адрес
- **WHEN** профиль `basalt` задаёт `base_url: http://127.0.0.1:8004/` или не задаёт его
- **THEN** загрузка MUST пройти, а значение MUST остаться прежним

### Requirement: Профиль модели по API
Профиль `kind: api` SHALL задавать модель сервиса по API. Поля `base_url` и `model` SHALL быть обязательны: без любого из них загрузка конфига SHALL завершаться ошибкой с именем профиля и именем поля. Любое значение поля `executor` у профиля `api`, включая `cli`, SHALL давать ошибку загрузки: профиль не исполняет кандидатов. Ключ API в конфиге SHALL NOT храниться: в профиле нет поля для него.

#### Scenario: Профиль GLM
- **WHEN** общий конфиг задаёт профиль `glm` с `kind: api`, `base_url: https://api.z.ai/api/anthropic`, `model: glm-5` и `family: glm` без `format` и `lane`
- **THEN** загрузка MUST пройти, формат профиля MUST быть `anthropic`, а полоса — `paid`

#### Scenario: Нет модели
- **WHEN** профиль `glm` с `kind: api` задаёт `base_url`, но не `model`
- **THEN** загрузка MUST вернуть ошибку, содержащую `glm` и `model`

#### Scenario: Исполнитель у профиля API
- **WHEN** профиль `glm` с `kind: api` задаёт `executor: native` или `executor: cli`
- **THEN** загрузка MUST вернуть ошибку, содержащую `glm` и `executor`

### Requirement: Формат профиля API
Поле `format` профиля `api` SHALL принимать значения `anthropic` (Anthropic Messages, по умолчанию) и `openai` (Chat Completions). Другое значение `format` либо `format` у профиля другого вида SHALL давать ошибку загрузки с именем профиля.

#### Scenario: Неизвестный формат
- **WHEN** профиль `gpt` с `kind: api` задаёт `format: responses`
- **THEN** загрузка MUST вернуть ошибку, содержащую `gpt` и `responses`

#### Scenario: Формат у стенда
- **WHEN** профиль `basalt` с `kind: local_stand` задаёт `format: openai`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `format`

### Requirement: Роли профиля API
Профиль `kind: api` SHALL NOT писать код роя, планировать и выбирать победителя: если после слияния слоёв его называет `default_local`, `default_paid` или `modes.<режим>.local` либо `modes.<режим>.paid`, загрузка конфига SHALL завершаться ошибкой с именем ключа и профиля; роль, которую не задал ни один ключ и которая берётся первым по имени профилем полосы, SHALL пропускать профили `api`. `modes.<режим>.orchestrator`, `modes.<режим>.reviewers` и оркестратор новых диалогов приложения SHALL принимать профиль `api`.

#### Scenario: Профиль API платной ролью
- **WHEN** общий конфиг задаёт профиль `glm` с `kind: api` и `default_paid: glm`
- **THEN** загрузка MUST вернуть ошибку, содержащую `default_paid` и `glm`

#### Scenario: Профиль API ролью режима
- **WHEN** общий конфиг задаёт профиль `glm` с `kind: api` и `modes.quality.paid: glm`
- **THEN** загрузка MUST вернуть ошибку, содержащую `modes.quality.paid` и `glm`

#### Scenario: Профиль API не берётся ролью по умолчанию
- **WHEN** общий конфиг задаёт профили `basalt` (`local_stand`), `aollama` (`api`, `lane: free`), `glm` (`api`) и `sonnet` (`claude_sub`), а `default_local` и `default_paid` не заданы
- **THEN** загрузка MUST пройти, и у каждого режима бесплатной ролью MUST быть `basalt`, а платной — `sonnet`

#### Scenario: Профиль API оркестратором режима
- **WHEN** общий конфиг задаёт профиль `glm` с `kind: api` и `modes.balanced.orchestrator: glm`
- **THEN** загрузка MUST пройти

#### Scenario: Профиль API ревьюером режима
- **WHEN** общий конфиг задаёт профиль `glm` с `kind: api` и `family: glm`, кандидаты идут на семействе `qwen`, и задано `modes.balanced.reviewers: [glm]`
- **THEN** загрузка MUST пройти

### Requirement: Профиль API только в общем конфиге
Слой репозитория `.fibe/profiles.yaml`, задающий профиль `kind: api`, SHALL давать ошибку загрузки с именем профиля и указанием задать его в общем конфиге: модель и адрес такого профиля решают, сколько стоит ход по ключу пользователя и куда уходит код.

#### Scenario: Профиль API в репозитории
- **WHEN** `.fibe/profiles.yaml` репозитория задаёт профиль `cheap` с `kind: api`
- **THEN** загрузка MUST вернуть ошибку, содержащую `cheap` и `shared config`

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

### Requirement: Признак картинок стенда
Профиль `local_stand` без поля `images` SHALL считаться принимающим картинки по полю `architecture.input_modalities` активной модели (элемент `data[0]` ответа `/v1/models`): есть `image` — принимает, список без `image` — не принимает. Если поля нет или запрос не удался, профиль SHALL считаться принимающим: недоступность стенда сообщит сам ход.

#### Scenario: Стенд сообщает картинки
- **WHEN** профиль `basalt` без поля `images`, а элемент `data[0]` ответа `/v1/models` содержит `architecture.input_modalities: ["text", "image"]`
- **THEN** модель `basalt` MUST считаться принимающей картинки

#### Scenario: Стенд без картинок
- **WHEN** профиль `basalt` без поля `images`, а элемент `data[0]` ответа `/v1/models` содержит `architecture.input_modalities: ["text"]`
- **THEN** модель `basalt` MUST считаться не принимающей картинки

#### Scenario: Поле важнее стенда
- **WHEN** профиль `basalt` задаёт `images: false`, а стенд сообщает `architecture.input_modalities: ["text", "image"]`
- **THEN** модель `basalt` MUST считаться не принимающей картинки

#### Scenario: Стенд не сообщает
- **WHEN** профиль `basalt` без поля `images`, а элемент `data[0]` ответа `/v1/models` не содержит `architecture`
- **THEN** модель `basalt` MUST считаться принимающей картинки

### Requirement: Поле профиля `web_search`
Профиль SHALL принимать необязательное поле `web_search: true|false`: получает ли его модель поиск в интернете от своего сервиса. Без поля поиск SHALL быть включён у профиля Claude (`kind: claude_sub` или `cli_template` с программой `claude`) и у профиля `api` формата `anthropic` с хостом `api.anthropic.com`, у остальных выключен. Значение, отличное от `true` и `false`, SHALL давать ошибку загрузки с именем профиля.

#### Scenario: Поиск по умолчанию у API Anthropic
- **WHEN** профиль `sonnet` с `kind: api`, `base_url: https://api.anthropic.com` и без поля `web_search`
- **THEN** модель `sonnet` MUST считаться получающей поиск

#### Scenario: Совместимый сервис без поля
- **WHEN** профиль `glm` с `kind: api`, `base_url: https://api.z.ai/api/anthropic` и без поля `web_search`
- **THEN** модель `glm` MUST считаться не получающей поиск

#### Scenario: Поиск включён полем
- **WHEN** профиль `glm` с `kind: api`, `base_url: https://api.z.ai/api/anthropic` задаёт `web_search: true`
- **THEN** модель `glm` MUST считаться получающей поиск

#### Scenario: Выключенный поиск у Claude
- **WHEN** профиль `opus` с `kind: claude_sub` задаёт `web_search: false`
- **THEN** модель `opus` MUST считаться не получающей поиск

#### Scenario: Неверное значение поиска
- **WHEN** профиль `sonnet` задаёт `web_search: yes please`
- **THEN** загрузка MUST вернуть ошибку, содержащую `sonnet` и `web_search`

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
