## ADDED Requirements

### Requirement: Исполнитель в строке истории планировщика
Строка ячейки журнала в промпте планировщика SHALL содержать исполнитель ячейки в виде `<class>/<workflow>/<local_model>/<executor>`.

#### Scenario: Ячейка нативного исполнителя
- **WHEN** в истории достаточная ячейка `bugfix`/`best_of_n`/`M` с `executor = native`
- **THEN** промпт планировщика MUST содержать `bugfix/best_of_n/M/native`
