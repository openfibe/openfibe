## ADDED Requirements

### Requirement: Команды набора инструментов в терминале кандидата
Белый список `terminal` кандидата, дожима и эскалации SHALL включать `commands` набора инструментов проекта (см. `project-toolchain`). Команда SHALL быть разрешена, если её первые слова совпадают со всеми словами записи списка: запись `npm test` разрешает `npm test -- --run`, но не `npm install`. Команды `go` и `gofmt` SHALL оставаться в списке только у набора `go`.

#### Scenario: Чужой менеджер пакетов
- **WHEN** набор проекта — `node`, и кандидат вызывает `cargo test`
- **THEN** результат MUST иметь признак ошибки с текстом `command not allowed`

#### Scenario: Установка пакета кандидатом
- **WHEN** набор проекта — `node`, и кандидат вызывает `npm install left-pad`
- **THEN** результат MUST иметь признак ошибки с текстом `command not allowed`

### Requirement: Менеджер пакетов у кандидата без сети
Команды набора в терминале кандидата SHALL исполняться с окружением `env` набора, которое отключает сеть его менеджера пакетов. У встроенных наборов: `node` — `npm_config_offline=true`, `python` — `PIP_NO_INDEX=1`, `rust` — `CARGO_NET_OFFLINE=true`.

#### Scenario: Тесты Node у кандидата
- **WHEN** набор проекта — `node`, и кандидат вызывает `terminal` с `npm test`
- **THEN** команда MUST исполниться с `npm_config_offline=true` в окружении

#### Scenario: Тесты Python у кандидата
- **WHEN** набор проекта — `python`, и кандидат вызывает `terminal` с `python -m pytest -q`
- **THEN** команда MUST исполниться с `PIP_NO_INDEX=1` в окружении

#### Scenario: Тесты Rust у кандидата
- **WHEN** набор проекта — `rust`, и кандидат вызывает `terminal` с `cargo test`
- **THEN** команда MUST исполниться с `CARGO_NET_OFFLINE=true` в окружении

## MODIFIED Requirements

### Requirement: Описание терминала называет ограничения go
У набора инструментов `go` описание инструмента `terminal` для модели SHALL называть, что `go` работает без сети и что `go get` и `go install` недоступны. У других наборов описание SHALL называть разрешённые команды набора и то, что менеджер пакетов работает без сети, а установка пакетов недоступна.

#### Scenario: Текст описания
- **WHEN** запрошены описания инструментов в режиме `implement` у набора `go`
- **THEN** описание `terminal` MUST содержать `without network access`, `go get` и `go install`

#### Scenario: Описание у набора `node`
- **WHEN** запрошены описания инструментов в режиме `implement` у набора `node`
- **THEN** описание `terminal` MUST содержать `npm test` и `without network access` и MUST NOT содержать `go get`
