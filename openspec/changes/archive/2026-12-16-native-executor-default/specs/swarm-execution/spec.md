## MODIFIED Requirements

### Requirement: Исполнитель кандидата в отчёте
Элемент кандидата в `report.json` (в том числе repair и эскалация) SHALL содержать `executor` — значение `executor` профиля, с которым кандидат реально запущен, а при пустом — исполнитель по умолчанию для вида профиля (`stand-profiles`). Для локальной полосы при заданном `RunSpec.ExecutorOverride` это значение переопределения.

#### Scenario: Профиль без поля executor
- **WHEN** кандидаты идут через профиль `local_stand` и профиль `claude_sub`, оба без поля `executor`
- **THEN** элемент первого в `report.json` MUST содержать `"executor": "native"`, второго — `"executor": "cli"`

#### Scenario: Нативный профиль
- **WHEN** кандидат идёт через профиль с `executor: native`
- **THEN** элемент кандидата в `report.json` MUST содержать `"executor": "native"`

#### Scenario: Переопределение локальной полосы
- **WHEN** локальный профиль без поля `executor`, прогон `--quality` идёт с `ExecutorOverride = native`, платный профиль — `cli`
- **THEN** кандидаты локальной полосы MUST содержать `"executor": "native"`, а платный кандидат — `"executor": "cli"`
