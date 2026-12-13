## MODIFIED Requirements

### Requirement: Границы контейнера
Контейнер SHALL запускаться без сети (кроме контейнера подготовки `setup` набора инструментов, см. `project-toolchain`), без скачивания образа и с урезанными правами. Рабочая копия SHALL монтироваться на запись по своему пути как рабочий каталог, кэш модулей — только на чтение, кэш сборки — отдельным каталогом. Окружение `fibe` SHALL NOT передаваться в контейнер; переменные прокси, которые рантайм подставляет из своих настроек, SHALL перекрываться пустыми значениями.

#### Scenario: Сеть и образ
- **WHEN** команда исполняется в контейнере
- **THEN** аргументы рантайма MUST содержать `--network none`, `--pull never`, `--init`, `--cap-drop ALL`, `--security-opt no-new-privileges` и `--pids-limit 4096`

#### Scenario: Монтирование
- **WHEN** команда исполняется в рабочей копии `/r/wt/c1` без записей `.git` при кэше модулей `/m` и кэше сборки `/b`
- **THEN** аргументы MUST содержать том `/r/wt/c1:/r/wt/c1`, рабочий каталог `/r/wt/c1`, том `/m:/go/pkg/mod:ro` и том `/b:/gocache`, и MUST NOT содержать других томов

#### Scenario: Окружение
- **WHEN** у процесса `fibe` задана переменная `SECRET_TOKEN=x`
- **THEN** аргументы рантайма MUST NOT содержать `SECRET_TOKEN`, а переменные контейнера MUST включать `HOME=/tmp`, `GOPROXY=off`, `GOFLAGS=-buildvcs=false`, `GOTOOLCHAIN=local`, `GOCACHE=/gocache` и `GOMODCACHE=/go/pkg/mod`

#### Scenario: Кэш модулей не задан
- **WHEN** кэш модулей не задан
- **THEN** аргументы MUST NOT содержать тома `/go/pkg/mod`

#### Scenario: Переменные прокси
- **WHEN** команда исполняется в контейнере
- **THEN** переменные контейнера MUST включать пустые `HTTP_PROXY`, `HTTPS_PROXY`, `FTP_PROXY`, `NO_PROXY`, `ALL_PROXY` и те же имена строчными буквами, а для рантайма `podman` аргументы MUST содержать `--http-proxy=false`

#### Scenario: Контейнер подготовки
- **WHEN** в контейнере исполняется `setup` набора инструментов
- **THEN** аргументы рантайма MUST NOT содержать `--network none`, а остальные ограничения этого требования MUST сохраняться

### Requirement: Отслеживаемый конфиг репозитория в песочнице
В режиме песочницы `fibe run`, `fibe do` и `fibe bench` SHALL отказывать до проверки песочницы, опроса стенда, вызова исполнителя и создания файлов, если `.fibe/profiles.yaml` репозитория отслеживается git и задаёт какому-либо профилю непустой `program` или `base_url` либо задаёт `toolchain.setup` или `toolchain.commands` (подготовка идёт с сетью, а `commands` расширяют права кандидата). У `fibe doctor` в этом случае проверка `sandbox` SHALL быть неуспешной. Ошибка и текст проверки SHALL называть эти поля.

#### Scenario: Закоммиченный конфиг задаёт адрес
- **WHEN** `.fibe/profiles.yaml` закоммичен и задаёт профилю `basalt` поля `base_url` и `program`, и `RunTask` вызван с песочницей
- **THEN** вызов MUST вернуть ошибку, содержащую `profiles.basalt.base_url` и `profiles.basalt.program`, а проверка песочницы, стенд и исполнитель MUST NOT вызываться

#### Scenario: Конфиг добавлен в индекс, но не закоммичен
- **WHEN** `.fibe/profiles.yaml` с `base_url` только добавлен в индекс, и `RunTask` вызван с песочницей
- **THEN** вызов MUST вернуть ошибку, содержащую `base_url`

#### Scenario: Файл пользователя
- **WHEN** `.fibe/profiles.yaml` с `base_url` git не отслеживает, и `RunTask` вызван с песочницей
- **THEN** отказа по этому требованию MUST NOT быть

#### Scenario: Закоммиченный конфиг без опасных полей
- **WHEN** закоммиченный `.fibe/profiles.yaml` задаёт только `gate_cmd` и `default_local`, и `RunTask` вызван с песочницей
- **THEN** отказа по этому требованию MUST NOT быть

#### Scenario: Без песочницы
- **WHEN** закоммиченный `.fibe/profiles.yaml` задаёт `base_url`, и `RunTask` вызван без песочницы
- **THEN** отказа по этому требованию MUST NOT быть

#### Scenario: fibe do
- **WHEN** закоммиченный `.fibe/profiles.yaml` задаёт `base_url`, и `fibe do` запущен с песочницей
- **THEN** вызов MUST завершиться ошибкой с `base_url`, а планировщик MUST NOT вызываться

#### Scenario: fibe bench
- **WHEN** закоммиченный `.fibe/profiles.yaml` задаёт `base_url`, и `fibe bench` запущен с песочницей
- **THEN** вызов MUST завершиться ошибкой с `base_url`, ни одна задача MUST NOT прогоняться, и каталог бенча MUST NOT создаваться

#### Scenario: fibe doctor
- **WHEN** закоммиченный `.fibe/profiles.yaml` задаёт `base_url`, и `fibe doctor` запущен с песочницей
- **THEN** проверка `sandbox` MUST быть неуспешной с `base_url` в тексте, и гейт MUST NOT запускаться

#### Scenario: Закоммиченный конфиг задаёт подготовку
- **WHEN** `.fibe/profiles.yaml` закоммичен и задаёт `toolchain.setup`, и `RunTask` вызван с песочницей
- **THEN** вызов MUST вернуть ошибку, содержащую `toolchain.setup`, и `setup` MUST NOT выполняться

#### Scenario: Закоммиченный конфиг задаёт только проверку
- **WHEN** `.fibe/profiles.yaml` закоммичен и задаёт только `toolchain.check` и `toolchain.tests`, и `RunTask` вызван с песочницей
- **THEN** отказа по этому требованию MUST NOT быть: проверка исполняет код репозитория так же, как `gate_cmd`
