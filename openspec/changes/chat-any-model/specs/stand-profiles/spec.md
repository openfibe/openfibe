## ADDED Requirements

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

### Requirement: Профиль API ведёт только диалог
Профиль `kind: api` SHALL NOT быть ролью роя: если после слияния слоёв его называет `default_local`, `default_paid` или `modes.<режим>.local` либо `modes.<режим>.paid`, загрузка конфига SHALL завершаться ошибкой с именем ключа и профиля; роль, которую не задал ни один ключ и которая берётся первым по имени профилем полосы, SHALL пропускать профили `api`. `modes.<режим>.orchestrator` и оркестратор новых диалогов приложения SHALL принимать профиль `api`.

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

### Requirement: Профиль API только в общем конфиге
Слой репозитория `.fibe/profiles.yaml`, задающий профиль `kind: api`, SHALL давать ошибку загрузки с именем профиля и указанием задать его в общем конфиге: модель и адрес такого профиля решают, сколько стоит ход по ключу пользователя и куда уходит код.

#### Scenario: Профиль API в репозитории
- **WHEN** `.fibe/profiles.yaml` репозитория задаёт профиль `cheap` с `kind: api`
- **THEN** загрузка MUST вернуть ошибку, содержащую `cheap` и `shared config`

## MODIFIED Requirements

### Requirement: Полоса профиля соответствует виду
Профиль, который запускает `claude` пользователя, — любой `kind`, кроме `local_stand`, `api` и кроме `cli_template` с заданной `program`, имя файла которой не `claude` (без учёта регистра), — SHALL быть в платной полосе: `lane: free` у него SHALL давать ошибку загрузки конфига с именем профиля. Незаданная полоса SHALL считаться `free` у `local_stand` и `paid` у остальных. У профиля `api` полоса `free` SHALL быть допустима: это свой сервер пользователя. Значение `lane`, отличное от `free` и `paid`, SHALL давать ошибку загрузки с именем профиля.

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
