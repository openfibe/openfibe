## ADDED Requirements

### Requirement: Вложенный bare-репозиторий в песочнице
В режиме песочницы и при повторном выборе после неё `claude` обеих полос SHALL получать в окружении настройку git `safe.bareRepository=explicit`, чтобы `git`, запущенный в закоммиченном каталоге, похожем на bare-репозиторий, отказывал, а не исполнял программу из его `config`. Настройки, которые пользователь передал через `GIT_CONFIG_COUNT`, SHALL сохраняться.

#### Scenario: claude в песочнице
- **WHEN** исполнитель `cli` получает запрос в режиме песочницы, на локальном или платном профиле, в любом режиме
- **THEN** git с окружением процесса MUST видеть `safe.bareRepository` = `explicit`

#### Scenario: Настройки пользователя в окружении
- **WHEN** в окружении `fibe` заданы `GIT_CONFIG_COUNT=1`, `GIT_CONFIG_KEY_0=core.abbrev`, `GIT_CONFIG_VALUE_0=12`
- **THEN** git с окружением процесса MUST видеть и `core.abbrev` = `12`, и `safe.bareRepository` = `explicit`

#### Scenario: Без песочницы
- **WHEN** тот же запрос сделан без песочницы
- **THEN** `GIT_CONFIG_COUNT` в окружении процесса MUST остаться таким, каким был у `fibe`
