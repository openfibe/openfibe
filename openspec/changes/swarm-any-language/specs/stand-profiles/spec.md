## MODIFIED Requirements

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

### Requirement: Диагностика стенда и гейта (`fibe doctor`)
Команда `fibe doctor` SHALL проверять доступность локального стенда, выводить активный `model_id`, проверять наличие `git` и `claude` CLI, программы набора инструментов проекта (`go` у набора `go`, первое слово `check` у других) и запускаемость команды гейта; выводить набор проекта и откуда он взят (конфиг или манифест) либо причину, почему набора нет. С флагом `--cheap` отсутствие `claude` SHALL NOT быть отказом, если профиль `default_local` использует встроенный исполнитель (`executor: native`).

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

#### Scenario: Набор проекта в диагностике
- **WHEN** в корне отслеживается только `package.json`, и запущен `fibe doctor`
- **THEN** отчёт MUST содержать проверку `toolchain` с текстом `node (manifest package.json)`, проверять наличие `npm` и MUST NOT требовать `go`

#### Scenario: Два манифеста в диагностике
- **WHEN** в корне отслеживаются `go.mod` и `package.json`, `toolchain` не задан, и запущен `fibe doctor`
- **THEN** проверка `toolchain` MUST быть неуспешной, а её текст MUST называть оба манифеста и подсказывать строку `toolchain: {name: go}`
