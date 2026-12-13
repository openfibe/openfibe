## ADDED Requirements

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
`web_search: true` у `local_stand`, у профиля формата `openai` и у `cli_template` с программой не `claude` SHALL давать ошибку загрузки с именем профиля и `web_search`: у таких моделей нет поиска сервиса.

#### Scenario: Поиск у стенда
- **WHEN** профиль `basalt` с `kind: local_stand` задаёт `web_search: true`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `web_search`

#### Scenario: Поиск у формата OpenAI
- **WHEN** профиль `ollama` с `kind: api` и `format: openai` задаёт `web_search: true`
- **THEN** загрузка MUST вернуть ошибку, содержащую `ollama` и `web_search`
