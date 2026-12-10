## ADDED Requirements

### Requirement: Песочница claude не расширяет права агента чтения
В режиме только чтения исполнитель `cli` SHALL передавать `claude` флагом `--settings` настройку `sandbox.autoAllowBashIfSandboxed` = `false`: иначе при `sandbox.enabled` в настройках пользователя или репозитория `claude` исполняет любую команду `Bash` без вопроса. В пишущих режимах он SHALL NOT передавать раздел `sandbox`.

#### Scenario: Режим только чтения
- **WHEN** исполнитель `cli` получает запрос режима `readonly` на локальном или платном профиле, с флагом `--sandbox` команды `fibe` или без него
- **THEN** аргументы MUST содержать ровно один `--settings` до списков инструментов, и его раздел `sandbox` MUST состоять из одного ключа `autoAllowBashIfSandboxed` = `false`

#### Scenario: Пишущие режимы
- **WHEN** исполнитель `cli` получает запрос режима `implement` или `test_only`, с флагом `--sandbox` команды `fibe` или без него
- **THEN** на локальном профиле раздела `sandbox` в `--settings` MUST NOT быть, а на платном MUST NOT быть самого флага

## MODIFIED Requirements

### Requirement: Локальный профиль `cli` обращается только к своему стенду
На профиле `local_stand` исполнитель `cli` SHALL передавать `claude` адрес, ключ, имена моделей и размер контекста стенда флагом `--settings`, а не только переменными окружения. Переменные, которые уводят запросы к другому провайдеру или несут учётные данные пользователя, он SHALL делать пустыми и в этом флаге, и в окружении процесса. Адрес, модели и окружение платной полосы он SHALL NOT менять.

#### Scenario: Адрес стенда во флаге настроек
- **WHEN** исполнитель `cli` получает запрос на профиле `local_stand` с `base_url: http://127.0.0.1:8004/`, с песочницей или без неё, в любом режиме
- **THEN** аргументы MUST содержать ровно один `--settings` до списков инструментов, и его раздел `env` MUST задавать `ANTHROPIC_BASE_URL` = `http://127.0.0.1:8004`, `ANTHROPIC_API_KEY` = `local`, `CLAUDE_CODE_MAX_CONTEXT_TOKENS` и имя модели стенда в `ANTHROPIC_MODEL`, `ANTHROPIC_DEFAULT_OPUS_MODEL`, `ANTHROPIC_DEFAULT_SONNET_MODEL`, `ANTHROPIC_DEFAULT_HAIKU_MODEL` и `CLAUDE_CODE_SUBAGENT_MODEL`

#### Scenario: У пользователя включён облачный провайдер
- **WHEN** в окружении `fibe` заданы `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_CUSTOM_HEADERS`, `ANTHROPIC_UNIX_SOCKET` и `CLAUDE_CODE_USE_` с окончаниями `BEDROCK`, `VERTEX`, `FOUNDRY`, `MANTLE`, `ANTHROPIC_AWS`, `ANTHROPIC_GOOGLE_CLOUD` и `GATEWAY`, и запрос идёт на профиле `local_stand`
- **THEN** все десять MUST быть пустыми и в разделе `env` флага `--settings`, и в окружении процесса `claude`

#### Scenario: Платная полоса
- **WHEN** в окружении `fibe` задано `CLAUDE_CODE_USE_BEDROCK=1`, и запрос любого режима идёт на профиле `claude_sub` или `api`
- **THEN** если флаг `--settings` передан, раздела `env` в нём MUST NOT быть, а в окружении процесса MUST остаться `CLAUDE_CODE_USE_BEDROCK=1`
