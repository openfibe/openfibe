## MODIFIED Requirements

### Requirement: Выбор исполнителя по профилю
Ядро по умолчанию SHALL передавать запрос `NativeExecutor`, если исполнитель профиля — `native` (явно или по умолчанию) или профиль — `kind: api`, и `CLIExecutor` — в остальных случаях. Неподключённый (nil) выбранный исполнитель SHALL давать ошибку, а не панику.

#### Scenario: Маршрутизация
- **WHEN** `Dispatch` получает запрос профиля `local_stand` с пустым `Profile.Executor`, затем с `executor: cli`, затем профиля `claude_sub` с пустым полем
- **THEN** первый MUST уйти в исполнитель `Native`, второй и третий — в `CLI`

#### Scenario: Исполнитель не подключён
- **WHEN** `Dispatch` без `Native` получает запрос с `Profile.Executor: native`
- **THEN** `Run` MUST вернуть ошибку

#### Scenario: Маршрут профиля API
- **WHEN** `Dispatch` получает запрос с профилем `kind: api` и пустым `Profile.Executor`
- **THEN** запрос MUST уйти в исполнитель `Native`, а `claude` MUST NOT запускаться
