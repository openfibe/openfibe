## MODIFIED Requirements

### Requirement: Исполнитель в строке журнала
Отчёт прогона SHALL содержать `local_executor` — исполнитель локального профиля прогона: значение `RunSpec.ExecutorOverride`, если оно задано, иначе исполнитель профиля, явный или по умолчанию (`stand-profiles`). `executor` строки SHALL быть `local_executor` отчёта; для отчёта без него (записанного до этой версии) — исполнителем первого кандидата бесплатной полосы, без такого кандидата — первого кандидата, без кандидатов — `cli`. Ячейки сводки SHALL различаться по `executor`.

#### Scenario: Нативный локальный кандидат
- **WHEN** `fibe run` идёт с профилем бесплатной полосы `executor: native`
- **THEN** записанная в журнал строка прогона MUST содержать `executor = native`

#### Scenario: Локальный профиль без поля
- **WHEN** прогон идёт с локальным профилем без поля `executor` и без `ExecutorOverride`
- **THEN** `local_executor` отчёта и `executor` строки журнала MUST быть `native`

#### Scenario: Два исполнителя одной модели
- **WHEN** в журнале две строки `bugfix`/`best_of_n`/`M`, одна с `executor = cli`, другая с `executor = native`, и выполнен `fibe report --json`
- **THEN** вывод MUST содержать две ячейки с `n = 1`: первой — с `executor = cli`, второй — с `executor = native`

#### Scenario: Прогон без кандидатов
- **WHEN** прогон с локальным профилем `executor: native` завершился без кандидатов (например, `test_author` не справился или прогон прерван до роя)
- **THEN** строка журнала MUST содержать `executor = native`

#### Scenario: Старый отчёт без кандидатов
- **WHEN** строка журнала строится по отчёту без `local_executor` и без кандидатов
- **THEN** она MUST содержать `executor = cli`

#### Scenario: Переопределение исполнителя
- **WHEN** локальный профиль без поля `executor`, и прогон идёт с `ExecutorOverride = native`
- **THEN** `report.json` MUST содержать `local_executor = native`

#### Scenario: Переопределение на cli
- **WHEN** локальный профиль без поля `executor`, и прогон идёт с `ExecutorOverride = cli`
- **THEN** `local_executor` и `executor` кандидатов в `report.json` MUST быть `cli`
