## ADDED Requirements

### Requirement: Git в песочнице не исполняет программы рабочей копии
В режиме песочницы и при повторном выборе после неё `git`, который запускают `claude` обеих полос и инструмент `terminal` встроенного исполнителя, SHALL NOT исполнять хуки, `core.fsmonitor` и программы из `config` каталога, похожего на bare-репозиторий; у `terminal` — также внешний дифф и textconv. Остальные настройки пользователя, в том числе переданные через `GIT_CONFIG_COUNT`, SHALL сохраняться.

#### Scenario: claude в песочнице
- **WHEN** исполнитель `cli` получает запрос в режиме песочницы, на локальном или платном профиле, а в настройках git пользователя `core.hooksPath=.githooks`, `core.fsmonitor=./mon.sh` и секция `[hook "Lint"]`
- **THEN** git с окружением процесса MUST видеть `safe.bareRepository` = `explicit`, `core.hooksPath` = `/dev/null`, `core.fsmonitor` = `false` и `hook.Lint.enabled` = `false`

#### Scenario: Настройки пользователя в окружении
- **WHEN** в окружении `fibe` заданы `GIT_CONFIG_COUNT=1`, `GIT_CONFIG_KEY_0=core.abbrev`, `GIT_CONFIG_VALUE_0=12`, и запрос сделан в режиме песочницы
- **THEN** git с окружением процесса MUST видеть и `core.abbrev` = `12`, и настройки из предыдущего сценария

#### Scenario: Повторный выбор
- **WHEN** исполнитель `cli` получает запрос без песочницы, но с требованием не читать настройки репозитория (судья `fibe select` после прогона в песочнице)
- **THEN** git с окружением процесса MUST видеть те же настройки, что и в песочнице

#### Scenario: Без песочницы
- **WHEN** запрос сделан без песочницы и без этого требования
- **THEN** git с окружением процесса MUST видеть `core.hooksPath` пользователя, а `safe.bareRepository` MUST остаться незаданной

#### Scenario: Настройки git испорчены
- **WHEN** запрос сделан в режиме песочницы, а файл настроек git пользователя не разбирается
- **THEN** исполнитель `cli` MUST вернуть ошибку с текстом git, а `claude` MUST NOT запуститься

#### Scenario: Инструмент terminal в песочнице
- **WHEN** в режиме песочницы настройки git пользователя задают относительным путём файл рабочей копии как хук (`core.hooksPath` или секция `[hook]`), `core.fsmonitor`, `diff.external`, `diff.<драйвер>.command` или `textconv`, и агент выполняет `git status`, `git diff`, `git log -p` и `git show HEAD`
- **THEN** команды MUST пройти, `git diff` MUST показать правку, а файл рабочей копии MUST NOT исполниться

#### Scenario: Инструмент terminal и испорченные настройки git
- **WHEN** в режиме песочницы файл настроек git пользователя не разбирается, и агент выполняет `git status`
- **THEN** результат MUST иметь признак ошибки с текстом `подготовка настроек git`

#### Scenario: Инструмент terminal без песочницы
- **WHEN** песочницы нет, и агент выполняет `git status`
- **THEN** настройки git пользователя MUST действовать
