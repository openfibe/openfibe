## ADDED Requirements

### Requirement: Адрес репозитория из окружения не действует
Программа `fibe` до выполнения любой команды SHALL убирать из своего окружения переменные git, которые указывают на конкретный репозиторий: `GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_COMMON_DIR`, `GIT_OBJECT_DIRECTORY`, `GIT_ALTERNATE_OBJECT_DIRECTORIES`, `GIT_PREFIX`, `GIT_CONFIG`, `GIT_NAMESPACE`, `GIT_QUARANTINE_PATH` и прочие из списка `git rev-parse --local-env-vars`.

#### Scenario: Гейт пишет в свой временный репозиторий
- **WHEN** `fibe` запущен с `GIT_DIR` и `GIT_INDEX_FILE` репозитория пользователя, а команда гейта выполняет `git init` и `git add -A` во временном каталоге
- **THEN** во временном каталоге MUST появиться свой `.git`, а индекс пользователя MUST остаться прежним

#### Scenario: Полный список
- **WHEN** в окружении `fibe` заданы все переменные из `git rev-parse --local-env-vars`, `GIT_NAMESPACE` и `GIT_QUARANTINE_PATH`
- **THEN** команда гейта MUST NOT получить ни одной из них, кроме `GIT_CONFIG_PARAMETERS` и `GIT_CONFIG_COUNT`

### Requirement: Остальное окружение git сохраняется
Переменные git, которые не указывают на репозиторий, SHALL доходить до программ, запускаемых `fibe`, как прежде, в том числе `GIT_CONFIG_PARAMETERS` и `GIT_CONFIG_COUNT`: это настройки, заданные пользователем.

#### Scenario: Настройки пользователя
- **WHEN** в окружении `fibe` заданы `GIT_CONFIG_GLOBAL`, `GIT_CONFIG_COUNT` с парой, `GIT_CONFIG_PARAMETERS`, `GIT_SSH_COMMAND` и `GIT_AUTHOR_NAME`
- **THEN** команда гейта MUST получить их с прежними значениями
