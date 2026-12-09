## MODIFIED Requirements

### Requirement: Результат задачи бенча
По каждой задаче SHALL записываться: `id`, `status` отчёта, `error` (ошибка подготовки или `RunTask`), `run_dir`, число кандидатов локальной полосы, зелёных среди них (гейт пройден, нет DQ), дисквалифицированных, по таймауту, длительности кандидатов в секундах, вердикт судьи (синтетический вердикт с `unjudged` — не вердикт; при взятом платном кандидате роя вердикт — `all_incomplete`, если судья отклонил локальных, иначе пусто), признак «судья принял» (`winner` с `winner_index > 0`), `probes_total`, `probes_passed` (как в журнале), `wall_sec`, `paid_calls`, локальные токены.

#### Scenario: Задача с двумя зелёными
- **WHEN** отчёт задачи содержит три кандидата локальной полосы (два зелёных, один `DQ_TEST_TAMPERED`), вердикт `winner` с `winner_index = 2` и четыре зонда, из которых победитель прошёл три
- **THEN** результат MUST содержать `candidates = 3`, `green = 2`, `dq = 1`, `judge_verdict = winner`, `judge_accepted = true`, `probes_total = 4`, `probes_passed = 3`

#### Scenario: Вердикт без судьи
- **WHEN** отчёт `--cheap` содержит синтетический вердикт `winner` с `unjudged = true`
- **THEN** результат MUST содержать пустой `judge_verdict` и `judge_accepted = false`, а сводка — `judged = 0` без `judge_accept_rate`

#### Scenario: Платный кандидат не считается
- **WHEN** отчёт содержит два кандидата локальной полосы и одного платной (`--quality`)
- **THEN** результат MUST содержать `candidates = 2`

#### Scenario: Взят платный кандидат роя
- **WHEN** в отчёте победитель — платный кандидат роя, а `paid_pick` — `judge_rejected`, `no_green` или `not_judged`
- **THEN** `judge_accepted` MUST быть `false`, а `judge_verdict` MUST быть `all_incomplete` для `judge_rejected` и пустым для остальных
