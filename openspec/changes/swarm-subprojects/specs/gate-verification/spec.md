## MODIFIED Requirements

### Requirement: Режим регрессии (`regression`)
В режиме `gate_mode: regression` система SHALL проверять, что базовый коммит зелёный, кандидат остаётся зелёным и не является пустым диффом. Отказ на красной базе SHALL содержать последние 2000 байт вывода гейта на базе.

#### Scenario: Пустой дифф в режиме регрессии
- **WHEN** кандидат в режиме `regression` не внёс изменений в исходные файлы
- **THEN** кандидат MUST быть дисквалифицирован как пустое изменение до этапа сравнения судьёй

#### Scenario: Регрессия на красной базе
- **WHEN** `gate_mode = regression`, а гейт на базе завершается с ненулевым кодом и печатает `boom`
- **THEN** прогон MUST завершиться до кандидатов с причиной, содержащей `boom`

## ADDED Requirements

### Requirement: Вывод проверки на красной базе
Если в режиме `red_green` гейт на базе красный, `--frozen-tests` не переданы и шаг `test_author` не выполнялся, поле отчёта `base_check_output` SHALL содержать последние 2000 байт вывода гейта на базе. Если такой прогон запущен из чата приложения и завершился статусом, отличным от `READY_FOR_REVIEW`, `READY_FOR_REVIEW_UNJUDGED`, `JUDGE_UNAVAILABLE` и `INTERRUPTED`, итог роя SHALL содержать `the project check already failed on the base commit before the swarm` и этот вывод.

#### Scenario: Посторонние падения на базе
- **WHEN** гейт на базе падает из-за интеграционного теста с выводом `db down`, все кандидаты красные, и прогон запущен из чата
- **THEN** итог роя MUST содержать `the project check already failed on the base commit before the swarm` и `db down`

#### Scenario: Тест человека на базе
- **WHEN** в режиме `red_green` переданы `--frozen-tests`, а гейт на базе красный
- **THEN** поля `base_check_output` в отчёте MUST NOT быть
