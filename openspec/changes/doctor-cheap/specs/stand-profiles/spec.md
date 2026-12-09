## MODIFIED Requirements

### Requirement: Диагностика стенда и гейта (`fibe doctor`)
Команда `fibe doctor` SHALL проверять доступность локального стенда, выводить активный `model_id`, проверять наличие `git`/`go`/`claude` CLI и запускаемость настроенной команды гейта. С флагом `--cheap` отсутствие `claude` SHALL NOT быть отказом, если профиль `default_local` использует встроенный исполнитель (`executor: native`).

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

#### Scenario: Без флага claude обязателен
- **WHEN** `claude` нет в `PATH`, профиль `default_local` использует `executor: native`, и диагностика запущена без `--cheap`
- **THEN** проверка `cli:claude` MUST быть неуспешной (`FAIL`), её текст MUST содержать `not found in PATH`, режимы `fibe run` и `fibe bench` и подсказку `fibe doctor --cheap`, а отчёт MUST быть неуспешным

#### Scenario: Режим cheap с исполнителем cli
- **WHEN** `claude` нет в `PATH`, профиль `default_local` использует исполнитель `cli` (явно или по умолчанию) либо профиля `default_local` нет, и диагностика запущена с `--cheap`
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
