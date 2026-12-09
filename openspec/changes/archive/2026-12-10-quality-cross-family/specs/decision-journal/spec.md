## MODIFIED Requirements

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
