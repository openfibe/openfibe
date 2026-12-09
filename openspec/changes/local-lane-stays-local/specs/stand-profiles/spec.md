## ADDED Requirements

### Requirement: Полоса профиля соответствует виду
Профиль, который запускает `claude` пользователя, — любой `kind`, кроме `local_stand` и кроме `cli_template` с заданной `program`, — SHALL быть в платной полосе: `lane: free` у него SHALL давать ошибку загрузки конфига с именем профиля. Незаданная полоса SHALL считаться `free` у `local_stand` и `paid` у остальных. Значение `lane`, отличное от `free` и `paid`, SHALL давать ошибку загрузки с именем профиля.

#### Scenario: Подписочный профиль объявлен бесплатным
- **WHEN** профиль `sonnet` с `kind: claude_sub` задаёт `lane: free`
- **THEN** загрузка MUST вернуть ошибку, содержащую `sonnet` и `lane must be paid`

#### Scenario: Опечатка в виде профиля
- **WHEN** профиль `basalt` задаёт `kind: local-stand` и `lane: free`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `local-stand`

#### Scenario: Полоса не задана
- **WHEN** профили `basalt` (`kind: local_stand`) и `sonnet` (`kind: claude_sub`) не задают `lane`
- **THEN** загрузка MUST пройти, полоса `basalt` MUST быть `free`, а `sonnet` — `paid`

#### Scenario: Неизвестная полоса
- **WHEN** профиль `basalt` задаёт `lane: cheap`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `cheap`

#### Scenario: Своя программа
- **WHEN** профиль `own` с `kind: cli_template` и `program: /opt/agent` задаёт `lane: free`
- **THEN** загрузка MUST пройти, а без `program` MUST вернуть ошибку, содержащую `own`

### Requirement: Локальный профиль по умолчанию бесплатный
Загрузка конфига SHALL завершаться ошибкой, если после слияния слоёв `default_local` называет профиль платной полосы: прогон отправил бы ему весь рой, минуя бюджет платных вызовов.

#### Scenario: Репозиторий назначает платный профиль локальным
- **WHEN** общий конфиг задаёт платный профиль `sonnet`, а `.fibe/profiles.yaml` репозитория — `default_local: sonnet`
- **THEN** загрузка MUST вернуть ошибку, содержащую `default_local` и `sonnet`

#### Scenario: Платный сервер с локальным API
- **WHEN** профиль `remote` с `kind: local_stand` задаёт `lane: paid`
- **THEN** загрузка MUST пройти, если `default_local` называет другой профиль, и MUST вернуть ошибку с `remote`, если `default_local` — `remote`

#### Scenario: Профиля нет
- **WHEN** `default_local` называет профиль, которого нет ни в одном слое
- **THEN** загрузка MUST пройти
