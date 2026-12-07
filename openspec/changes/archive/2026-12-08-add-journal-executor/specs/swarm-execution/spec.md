## ADDED Requirements

### Requirement: Исполнитель кандидата в отчёте
Элемент кандидата в `report.json` (в том числе repair и эскалация) SHALL содержать `executor` — значение `executor` профиля кандидата, а при пустом — `cli`.

#### Scenario: Профиль без поля executor
- **WHEN** кандидат идёт через профиль без поля `executor`
- **THEN** элемент кандидата в `report.json` MUST содержать `"executor": "cli"`

#### Scenario: Нативный профиль
- **WHEN** кандидат идёт через профиль с `executor: native`
- **THEN** элемент кандидата в `report.json` MUST содержать `"executor": "native"`
