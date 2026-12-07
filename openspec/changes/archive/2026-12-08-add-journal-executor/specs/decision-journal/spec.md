## MODIFIED Requirements

### Requirement: Содержимое строки журнала
Строка SHALL содержать: `run_id`, `task_id`, `repo` (абсолютный путь корня без символических ссылок), `class`, `entry_mode` (`run` или `do`), `slider`, `workflow` (`best_of_n`), `local_model`, `executor`, `jobs`, `gate_mode`, `candidates_total`, `candidates_green`, `used_test_author`, `probes_total`, `probes_passed`, `judge_verdict`, `judge_rejected_green`, `used_repair`, `used_escalate`, `final_status`, `local_in_tokens`, `local_out_tokens`, `paid_calls` (вместе с вызовами планировщика), `wall_sec`, `started_at`, `updated_at`.

#### Scenario: Поля совпадают с отчётом
- **WHEN** `fibe run --class bugfix` с тремя кандидатами, из которых два зелёных, завершился `READY_FOR_REVIEW` с вердиктом `winner`
- **THEN** строка MUST содержать `class = bugfix`, `entry_mode = run`, `workflow = best_of_n`, `candidates_total = 3`, `candidates_green = 2`, `judge_verdict = winner`, `judge_rejected_green = false`, `final_status = READY_FOR_REVIEW`, а `slider`, `gate_mode`, `paid_calls`, `local_in_tokens`, `local_out_tokens`, `wall_sec` и `started_at` MUST совпадать с `report.json`

#### Scenario: Строка прогона `fibe do`
- **WHEN** прогон `fibe do` с `plan_paid_calls = 1` и `paid_calls = 1` в `report.json` завершился
- **THEN** строка MUST содержать `entry_mode = do` и `paid_calls = 2`

### Requirement: Версия схемы журнала
Журнал SHALL хранить номер версии своей схемы. Пустая база или база с номером меньше известного (известная версия — 2) SHALL доводиться до известной схемы без потери строк при первой записи (требование «Миграция журнала версии 1»). База с номером больше известного (создана более новой версией `fibe`) SHALL NOT изменяться ни при записи, ни при `fibe report`; ошибка SHALL называть оба номера.

#### Scenario: Пустой файл базы
- **WHEN** `FIBE_JOURNAL` указывает на существующий пустой файл и в журнал записывается строка
- **THEN** запись MUST пройти, и строка MUST читаться обратно

#### Scenario: База более новой версии
- **WHEN** номер схемы в базе больше номера, известного этой версии `fibe`, и в журнал записывается строка
- **THEN** запись MUST завершиться ошибкой, называющей оба номера, файл базы MUST остаться побайтно прежним, а `fibe report` по этой базе MUST завершиться кодом `1` с той же ошибкой

### Requirement: Команда `fibe report`
`fibe report` SHALL печатать таблицу ячеек `(class, workflow, local_model, executor)` с колонкой «исполнитель» для репозитория `--repo` (по умолчанию `.`; путь сводится к абсолютному без символических ссылок) или для всех репозиториев при `--all`; `--repo` вместе с `--all` — ошибка использования (код `2`). Пустой класс SHALL печататься как «класс не указан».

#### Scenario: Таблица по репозиторию
- **WHEN** в журнале три строки репозитория по пути `A` (две `bugfix` на модели `M`, одна без класса на модели `M`) и одна строка репозитория `B`, и выполнен `fibe report --repo A --json`
- **THEN** вывод MUST содержать ровно две ячейки: `bugfix`/`best_of_n`/`M` с `n = 2` и пустой класс/`best_of_n`/`M` с `n = 1`; с `--all` MUST учитываться все четыре строки

#### Scenario: Пустой класс в тексте
- **WHEN** в журнале есть строка без класса, и выполнен `fibe report` без `--json`
- **THEN** вывод MUST содержать «класс не указан»

### Requirement: Состав ячейки отчёта
Ячейка SHALL содержать `n`, число строк каждого конечного статуса, число строк с `judge_rejected_green`, `used_repair` и `used_escalate`, средние `paid_calls` и `wall_sec`. Текст SHALL показывать для отбраковок, repair и эскалаций число и долю от `n`. `--json` SHALL выводить массив ячеек с полями `class`, `workflow`, `local_model`, `executor`, `n`, `statuses`, `judge_rejected_green`, `repairs`, `escalations`, `avg_paid_calls`, `avg_wall_sec`, `reliable`.

#### Scenario: Отбраковки и средние
- **WHEN** в ячейке две строки: одна с `judge_rejected_green = true`, `paid_calls = 3`, `wall_sec = 100`, `final_status = READY_FOR_REVIEW`, другая с `judge_rejected_green = false`, `paid_calls = 1`, `wall_sec = 300`, `final_status = NEEDS_HUMAN`
- **THEN** ячейка MUST содержать `judge_rejected_green = 1`, `avg_paid_calls = 2`, `avg_wall_sec = 200` и `statuses` с `READY_FOR_REVIEW = 1` и `NEEDS_HUMAN = 1`, а текстовый вывод — долю отбраковок `50%`

## ADDED Requirements

### Requirement: Исполнитель в строке журнала
Отчёт прогона SHALL содержать `local_executor` — исполнитель локального профиля прогона (`cli` при пустом поле профиля). `executor` строки SHALL быть `local_executor` отчёта; для отчёта без него (записанного до этой версии) — исполнителем первого кандидата бесплатной полосы, без такого кандидата — первого кандидата, без кандидатов — `cli`. Ячейки сводки SHALL различаться по `executor`.

#### Scenario: Нативный локальный кандидат
- **WHEN** `fibe run` идёт с профилем бесплатной полосы `executor: native`
- **THEN** записанная в журнал строка прогона MUST содержать `executor = native`

#### Scenario: Два исполнителя одной модели
- **WHEN** в журнале две строки `bugfix`/`best_of_n`/`M`, одна с `executor = cli`, другая с `executor = native`, и выполнен `fibe report --json`
- **THEN** вывод MUST содержать две ячейки с `n = 1`: первой — с `executor = cli`, второй — с `executor = native`

#### Scenario: Прогон без кандидатов
- **WHEN** прогон с локальным профилем `executor: native` завершился без кандидатов (например, `test_author` не справился или прогон прерван до роя)
- **THEN** строка журнала MUST содержать `executor = native`

#### Scenario: Старый отчёт без кандидатов
- **WHEN** строка журнала строится по отчёту без `local_executor` и без кандидатов
- **THEN** она MUST содержать `executor = cli`

### Requirement: Миграция журнала версии 1
База версии 1 SHALL доводиться до версии 2 при первой записи без потери строк, в том числе при одновременной записи из двух процессов; прежние строки SHALL получать `executor = cli`. Чтение базы версии 1 (`fibe report`, история планировщика) SHALL NOT менять файл и SHALL давать строкам `executor = cli`. Отчёт без поля `executor` у кандидатов (записанный до этой версии) при `fibe select` SHALL давать строке `executor = cli`.

#### Scenario: Запись в базу версии 1
- **WHEN** в базе версии 1 есть строка `r1`, и в журнал записывается строка `r2` с `executor = native`
- **THEN** версия базы MUST стать 2, `r1` MUST читаться с `executor = cli`, а `r2` — с `executor = native`

#### Scenario: Одновременная запись в базу версии 1
- **WHEN** в базу версии 1 одновременно записываются строки `a` и `b`
- **THEN** обе записи MUST пройти, версия базы MUST стать 2, а в базе MUST быть строки `r1`, `a` и `b`

#### Scenario: Чтение базы версии 1
- **WHEN** в базе версии 1 есть строка `r1`, и выполнен `fibe report --json`
- **THEN** вывод MUST содержать ячейку с `executor = cli`, а файл базы MUST остаться побайтно прежним
