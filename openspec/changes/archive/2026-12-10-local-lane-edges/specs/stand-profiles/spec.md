## ADDED Requirements

### Requirement: Адрес стенда без учётных данных
Загрузка конфига SHALL завершаться ошибкой с именем профиля, если его `base_url` содержит имя пользователя или пароль либо он не является адресом `http` или `https` с хостом. Ни адрес, ни его части в сообщение SHALL NOT попадать.

#### Scenario: Пароль в адресе
- **WHEN** профиль `basalt` задаёт `base_url: http://user:s3cret@stand:8004`, с исполнителем `cli` или `native`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `base_url` и не содержащую `s3cret`

#### Scenario: Только имя или только пароль в адресе
- **WHEN** профиль `basalt` задаёт `base_url: http://tok3n@stand:8004` или `base_url: https://:tok3n@stand`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `base_url` и не содержащую `tok3n`

#### Scenario: Адрес не разбирается
- **WHEN** профиль `basalt` задаёт `base_url: user:s3cret@stand:8004`, `base_url: stand:8004`, `base_url: ftp://stand/`, `base_url: http:///path` или строку из одних пробелов
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `base_url` и не содержащую ни `s3cret`, ни `stand`

#### Scenario: Обычный адрес
- **WHEN** профиль `basalt` задаёт `base_url: http://127.0.0.1:8004/` или не задаёт его
- **THEN** загрузка MUST пройти, а значение MUST остаться прежним

## MODIFIED Requirements

### Requirement: Полоса профиля соответствует виду
Профиль, который запускает `claude` пользователя, — любой `kind`, кроме `local_stand` и кроме `cli_template` с заданной `program`, имя файла которой не `claude` (без учёта регистра), — SHALL быть в платной полосе: `lane: free` у него SHALL давать ошибку загрузки конфига с именем профиля. Незаданная полоса SHALL считаться `free` у `local_stand` и `paid` у остальных. Значение `lane`, отличное от `free` и `paid`, SHALL давать ошибку загрузки с именем профиля.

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
- **THEN** загрузка MUST пройти, а полоса профиля MUST остаться `free`

#### Scenario: Шаблон без своей программы
- **WHEN** профиль `own` с `kind: cli_template` без `program` задаёт `lane: free`
- **THEN** загрузка MUST вернуть ошибку, содержащую `own` и `lane must be paid`

#### Scenario: Своя программа — сам claude
- **WHEN** профиль `own` с `kind: cli_template` задаёт `lane: free` и `program: claude`, `program: /usr/local/bin/claude`, `program: ./claude` или `program: Claude`
- **THEN** загрузка MUST вернуть ошибку, содержащую `own` и `lane must be paid`
