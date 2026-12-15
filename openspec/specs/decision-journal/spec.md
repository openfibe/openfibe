# decision-journal Specification

## Purpose
TBD - created by archiving change add-journal-store. Update Purpose after archive.

## Requirements

### Requirement: Расположение и права журнала
Журнал прогонов SHALL быть одной SQLite-базой на пользователя: путь из переменной окружения `FIBE_JOURNAL`, если она непуста, иначе `~/.local/share/fibe/journal.db`. Недостающий каталог базы SHALL создаваться с правами `0700`, новый файл базы — с правами `0600`; права уже существующих каталога и файла SHALL NOT меняться.

#### Scenario: Журнал по пути из переменной окружения
- **WHEN** `FIBE_JOURNAL` указывает на файл в несуществующем каталоге и в журнал записана строка прогона
- **THEN** каталог MUST быть создан с правами `0700`, файл базы — с правами `0600`, и в базе MUST быть ровно одна строка

### Requirement: Версия схемы журнала
Журнал SHALL хранить номер версии своей схемы. Пустая база или база с номером меньше известного (известная версия — 2) SHALL доводиться до известной схемы без потери строк при первой записи (требование «Миграция журнала версии 1»). База с номером больше известного (создана более новой версией `fibe`) SHALL NOT изменяться ни при записи, ни при `fibe report`; ошибка SHALL называть оба номера.

#### Scenario: Пустой файл базы
- **WHEN** `FIBE_JOURNAL` указывает на существующий пустой файл и в журнал записывается строка
- **THEN** запись MUST пройти, и строка MUST читаться обратно

#### Scenario: База более новой версии
- **WHEN** номер схемы в базе больше номера, известного этой версии `fibe`, и в журнал записывается строка
- **THEN** запись MUST завершиться ошибкой, называющей оба номера, файл базы MUST остаться побайтно прежним, а `fibe report` по этой базе MUST завершиться кодом `1` с той же ошибкой

### Requirement: Строка журнала после `fibe run`
Каждый `fibe run`, прошедший предполётную проверку, SHALL записать в журнал одну строку при любом конечном статусе (`READY_FOR_REVIEW`, `READY_FOR_REVIEW_UNJUDGED`, `NEEDS_HUMAN`, `JUDGE_UNAVAILABLE`, `INTERRUPTED`), в том числе при сбое сохранения артефактов. Повторный `fibe run` с тем же `--id` SHALL записать новую строку. Прогон, завершившийся до создания отчёта, SHALL NOT писать строку.

#### Scenario: Два прогона с одним идентификатором
- **WHEN** дважды выполнен `fibe run --id t1`, оба прошли предполётную проверку
- **THEN** в журнале MUST быть две строки с `task_id = t1` и разными `run_id`, каждая совпадает с `run_id` в `report.json` своего прогона сразу после его завершения

#### Scenario: Провал предполётной проверки
- **WHEN** `fibe run` завершился ошибкой предполётной проверки гейта (база зелёная при `--frozen-tests`)
- **THEN** в журнале MUST NOT появиться строка

#### Scenario: Прерванный прогон
- **WHEN** контекст `fibe run` отменён после предполётной проверки, и прогон завершился статусом `INTERRUPTED`
- **THEN** в журнале MUST быть строка с `final_status = INTERRUPTED`, хотя контекст прогона уже отменён

### Requirement: Содержимое строки журнала
Строка SHALL содержать: `run_id`, `task_id`, `repo` (абсолютный путь корня без символических ссылок), `class`, `entry_mode` (`run` или `do`), `slider`, `workflow` (`best_of_n`), `local_model`, `executor`, `jobs`, `gate_mode`, `candidates_total`, `candidates_green`, `used_test_author`, `probes_total`, `probes_passed`, `judge_verdict`, `judge_rejected_green`, `used_repair`, `used_escalate`, `final_status`, `local_in_tokens`, `local_out_tokens`, `paid_calls` (вместе с вызовами планировщика), `wall_sec`, `started_at`, `updated_at`.

#### Scenario: Поля совпадают с отчётом
- **WHEN** `fibe run --class bugfix` с тремя кандидатами, из которых два зелёных, завершился `READY_FOR_REVIEW` с вердиктом `winner`
- **THEN** строка MUST содержать `class = bugfix`, `entry_mode = run`, `workflow = best_of_n`, `candidates_total = 3`, `candidates_green = 2`, `judge_verdict = winner`, `judge_rejected_green = false`, `final_status = READY_FOR_REVIEW`, а `slider`, `gate_mode`, `paid_calls`, `local_in_tokens`, `local_out_tokens`, `wall_sec` и `started_at` MUST совпадать с `report.json`

#### Scenario: Строка прогона `fibe do`
- **WHEN** прогон `fibe do` с `plan_paid_calls = 1` и `paid_calls = 1` в `report.json` завершился
- **THEN** строка MUST содержать `entry_mode = do` и `paid_calls = 2`

### Requirement: Модель и параллельность в строке
`local_model` SHALL быть идентификатором модели из блока `stand` отчёта, а без него — моделью первого кандидата бесплатной полосы; иначе пустой строкой. `jobs` SHALL быть `optimal_jobs` из блока `stand`, а без него — `0`.

#### Scenario: Прогон с опросом стенда
- **WHEN** стенд вернул модель `qwen/q` с `optimal_jobs = 3`
- **THEN** строка MUST содержать `local_model = qwen/q` и `jobs = 3`

### Requirement: Подсчёт кандидатов и зондов в строке
`candidates_total` SHALL быть числом кандидатов роя в отчёте, `candidates_green` — числом из них с пройденным гейтом и без дисквалификации; repair-кандидат и эскалация не считаются. `probes_total` SHALL быть числом файлов зондов, прогнанных на кандидатах, `probes_passed` — числом из них, прошедших на победителе (`0`, если победителя нет).

#### Scenario: Зонды на победителе
- **WHEN** в отчёте прогнаны два файла зондов, на победителе прошёл один
- **THEN** строка MUST содержать `probes_total = 2` и `probes_passed = 1`

### Requirement: Отбраковка зелёного гейта судьёй
`judge_rejected_green` SHALL быть истинным, если у прогона был хотя бы один зелёный недисквалифицированный кандидат роя и при этом судья вернул `all_incomplete` (в том числе когда после этого взят платный кандидат роя и вердикт в отчёте заменён) или был запущен `repair(1)`; иначе — ложным. `used_repair` и `used_escalate` SHALL отражать, запускались ли `repair(1)` и эскалация.

#### Scenario: Судья отверг зелёных кандидатов, repair выиграл
- **WHEN** первый судья вернул `all_incomplete` по зелёным кандидатам, `repair(1)` прошёл гейт, и второй судья выбрал его
- **THEN** строка MUST содержать `judge_rejected_green = true`, `used_repair = true`, `used_escalate = false`

#### Scenario: Ни одного зелёного кандидата
- **WHEN** в отчёте нет зелёных недисквалифицированных кандидатов роя, а `repair(1)` запускался
- **THEN** строка MUST содержать `candidates_green = 0` и `judge_rejected_green = false`

#### Scenario: После отказа судьи взят платный кандидат
- **WHEN** в `--quality` локальные и платный кандидаты зелёные, судья вернул `all_incomplete`, и победителем стал платный кандидат
- **THEN** строка MUST содержать `judge_rejected_green = true` и `used_repair = false`

#### Scenario: Платный кандидат взят без судьи
- **WHEN** в `--quality` победителем стал платный кандидат, а судья не вызывался
- **THEN** строка MUST содержать `judge_rejected_green = false`

### Requirement: Класс задачи
`fibe run` SHALL принимать флаг `--class` со значением из закрытого перечня `bugfix`, `feature`, `refactor`, `test`, `config_docs`, `perf_sec`. Значение вне перечня SHALL давать ошибку использования (код `2`) до опроса стенда и до любых изменений в репозитории и журнале. Без флага или с пустым значением класс SHALL быть пустым.

#### Scenario: Неизвестный класс
- **WHEN** выполнен `fibe run --class docs`
- **THEN** команда MUST завершиться кодом `2` с ошибкой, перечисляющей допустимые классы, без каталога прогона и без файла журнала

#### Scenario: Класс не указан
- **WHEN** выполнен `fibe run` без `--class`, прошедший предполётную проверку
- **THEN** строка журнала MUST содержать пустой `class`, а `report.json` MUST NOT содержать `task_class`

### Requirement: Связь отчёта со строкой журнала
`report.json`, записанный `fibe run`, SHALL содержать `run_id` (уникальный для каждого запуска), `started_at` (время начала прогона) и `task_class`, если класс указан. `fibe select` SHALL сохранять эти поля в перезаписанном отчёте без изменений.

#### Scenario: `fibe select` сохраняет поля
- **WHEN** `fibe select` выполнен по отчёту со статусом `JUDGE_UNAVAILABLE`, содержащему `run_id`, `started_at` и `task_class`, и судья вернул `winner`
- **THEN** перезаписанный `report.json` MUST содержать те же `run_id`, `started_at` и `task_class`

### Requirement: `fibe select` обновляет строку прогона
Если `fibe select` дошёл до вызова судьи, при любом исходе (выбор, повторный отказ судьи, прерывание, `NEEDS_HUMAN`) он SHALL заменить строку журнала с `run_id` отчёта строкой из перезаписанного отчёта, а если строки нет — создать её. `started_at` и `class` берутся из отчёта. Отказ до вызова судьи и отчёт без `run_id` SHALL NOT менять журнал.

#### Scenario: Выбор после недоступности судьи
- **WHEN** `fibe run` завершился `JUDGE_UNAVAILABLE` и записал строку, затем `fibe select` получил от судьи `winner` и собрал ветку
- **THEN** в журнале MUST остаться одна строка с этим `run_id`, с `final_status = READY_FOR_REVIEW`, `judge_verdict = winner`, `paid_calls` из перезаписанного `report.json` и прежним `started_at`

#### Scenario: Повторный отказ судьи
- **WHEN** `fibe select` вызвал судью, и тот снова упёрся в лимит
- **THEN** строка с этим `run_id` MUST содержать `final_status = JUDGE_UNAVAILABLE` и `paid_calls` из перезаписанного `report.json`

#### Scenario: Строки не было
- **WHEN** строки с `run_id` отчёта в журнале нет, а `fibe select` вызвал судью
- **THEN** в журнале MUST появиться строка с этим `run_id`, `class` из `task_class` отчёта, `started_at` из отчёта и остальными полями из перезаписанного `report.json`

#### Scenario: Отказ до вызова судьи
- **WHEN** `fibe select` отказал до вызова судьи (бюджет платных вызовов исчерпан)
- **THEN** строки журнала MUST остаться прежними

#### Scenario: Отчёт без `run_id`
- **WHEN** `fibe select` вызвал судью по отчёту без поля `run_id`
- **THEN** журнал MUST остаться без изменений, а ошибка журнала MUST NOT выдаваться

### Requirement: Сбой журнала не меняет исход
Если журнал не открылся или запись в него не удалась, `fibe run` и `fibe select` SHALL завершиться с тем же статусом, `report.json`, веткой и кодом выхода, что и без журнала, SHALL напечатать в `stderr` строку `Warning: journal write failed: <причина>`, а JSON-вывод (`--json`) SHALL содержать поле `journal_error` с причиной.

#### Scenario: Журнал недоступен
- **WHEN** путь журнала лежит внутри обычного файла, и прогон завершился `READY_FOR_REVIEW`
- **THEN** прогон MUST вернуть тот же статус без ошибки, ветка `fibe/<id>` MUST быть создана, отчёт MUST содержать непустой `journal_error`, а строка предупреждения MUST начинаться словами `Warning: journal write failed:`

### Requirement: Команда `fibe report`
`fibe report` SHALL печатать таблицу ячеек `(class, workflow, local_model, executor)` с колонкой `executor` для репозитория `--repo` (по умолчанию `.`; путь сводится к абсолютному без символических ссылок) или для всех репозиториев при `--all`; `--repo` вместе с `--all` — ошибка использования (код `2`). Пустой класс SHALL печататься как `class not set`.

#### Scenario: Таблица по репозиторию
- **WHEN** в журнале три строки репозитория по пути `A` (две `bugfix` на модели `M`, одна без класса на модели `M`) и одна строка репозитория `B`, и выполнен `fibe report --repo A --json`
- **THEN** вывод MUST содержать ровно две ячейки: `bugfix`/`best_of_n`/`M` с `n = 2` и пустой класс/`best_of_n`/`M` с `n = 1`; с `--all` MUST учитываться все четыре строки

#### Scenario: Пустой класс в тексте
- **WHEN** в журнале есть строка без класса, и выполнен `fibe report` без `--json`
- **THEN** вывод MUST содержать `class not set`

### Requirement: Состав ячейки отчёта
Ячейка SHALL содержать `n`, число строк каждого конечного статуса, число строк с `judge_rejected_green`, `used_repair` и `used_escalate`, средние `paid_calls` и `wall_sec`. Текст SHALL показывать для отбраковок, repair и эскалаций число и долю от `n`. `--json` SHALL выводить массив ячеек с полями `class`, `workflow`, `local_model`, `executor`, `n`, `statuses`, `judge_rejected_green`, `repairs`, `escalations`, `avg_paid_calls`, `avg_wall_sec`, `reliable`.

#### Scenario: Отбраковки и средние
- **WHEN** в ячейке две строки: одна с `judge_rejected_green = true`, `paid_calls = 3`, `wall_sec = 100`, `final_status = READY_FOR_REVIEW`, другая с `judge_rejected_green = false`, `paid_calls = 1`, `wall_sec = 300`, `final_status = NEEDS_HUMAN`
- **THEN** ячейка MUST содержать `judge_rejected_green = 1`, `avg_paid_calls = 2`, `avg_wall_sec = 200` и `statuses` с `READY_FOR_REVIEW = 1` и `NEEDS_HUMAN = 1`, а текстовый вывод — долю отбраковок `50%`

### Requirement: Порог достаточности данных
Каждая ячейка SHALL нести признак достаточности данных `reliable`, истинный при `n` не меньше порога. Порог SHALL браться из ключа `journal_min_n` конфигурации, если он больше нуля, иначе равен `10`. `fibe report` SHALL показывать и ячейки ниже порога, помечая их `not enough data`.

#### Scenario: Граница порога
- **WHEN** порог не задан, в одной ячейке девять строк, в другой десять
- **THEN** у первой ячейки `reliable` MUST быть ложным и в текстовой таблице MUST стоять пометка `not enough data`, у второй `reliable` MUST быть истинным и пометки MUST NOT быть

#### Scenario: Порог из конфигурации
- **WHEN** `journal_min_n: 2` и в ячейке две строки
- **THEN** у ячейки `reliable` MUST быть истинным

### Requirement: Пустой журнал
Если файла журнала нет или для выбранного репозитория в нём нет строк, `fibe report` SHALL завершиться кодом `0`, напечатав сообщение «журнал пуст» (с `--json` — пустой массив `[]` и ничего больше в `stdout`); файл журнала SHALL NOT создаваться.

#### Scenario: Журнала нет
- **WHEN** `FIBE_JOURNAL` указывает на несуществующий файл и выполнен `fibe report`
- **THEN** команда MUST завершиться кодом `0` с сообщением, содержащим «журнал пуст», а файл MUST NOT появиться

#### Scenario: Журнала нет, `--json`
- **WHEN** `FIBE_JOURNAL` указывает на несуществующий файл и выполнен `fibe report --json`
- **THEN** `stdout` MUST содержать ровно `[]` (с переводом строки), код выхода MUST быть `0`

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
