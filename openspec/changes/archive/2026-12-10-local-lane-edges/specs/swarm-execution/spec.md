## ADDED Requirements

### Requirement: Сохранённый вход claude не действует в локальной полосе
На профиле `local_stand` исполнитель `cli` SHALL передавать `claude` переменную `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST` = `1` и пустую `CLAUDE_CODE_HOST_CREDS_FILE` и в окружении процесса, и в разделе `env` флага `--settings`: без них вход пользователя в корпоративный шлюз Claude сильнее адреса стенда. На платных профилях этих переменных он SHALL NOT менять.

#### Scenario: Локальный профиль
- **WHEN** исполнитель `cli` получает запрос на профиле `local_stand` в любом режиме, с песочницей или без неё, а в окружении `fibe` заданы `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST=0` и `CLAUDE_CODE_HOST_CREDS_FILE=/x`
- **THEN** и в окружении процесса, и в `--settings` первая MUST быть `1`, а вторая — пустой

#### Scenario: Платный профиль
- **WHEN** исполнитель `cli` получает запрос на профиле `claude_sub`, а в окружении `fibe` этих переменных нет
- **THEN** в окружении процесса MUST NOT быть ни одной из них

### Requirement: Исполнитель cli требует адрес стенда
На профиле `local_stand` без `base_url` исполнитель `cli` SHALL вернуть ошибку и SHALL NOT запускать процесс: без адреса `claude` обратился бы к серверу Anthropic.

#### Scenario: Адрес не задан
- **WHEN** исполнитель `cli` получает запрос на профиле `local_stand` с пустым `base_url` или `base_url` из одних пробелов
- **THEN** он MUST вернуть ошибку, содержащую `base_url`, а программа агента MUST NOT запуститься

#### Scenario: Платный профиль без адреса
- **WHEN** исполнитель `cli` получает запрос на профиле `claude_sub`, у которого `base_url` нет
- **THEN** программа агента MUST запуститься
