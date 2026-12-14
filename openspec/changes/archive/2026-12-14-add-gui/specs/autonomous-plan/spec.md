# Spec Delta

## MODIFIED Requirements

### Requirement: Бюджет платных вызовов `fibe do`
Потолок платных вызовов `fibe do` SHALL быть `1` при `--cheap`, `5` при `--balanced` и `8` при `--quality`; параметр режима `max_paid_calls` (`run-modes`) SHALL заменять значение для `--balanced` и `--quality`. Прогон SHALL получать `max_paid_calls`, равный потолку минус вызовы планировщика (при `--cheap` — `0`).

#### Scenario: Остаток бюджета прогону
- **WHEN** `fibe do --balanced` потратил на план два вызова
- **THEN** `max_paid_calls` в `report.json` прогона MUST быть `3`, а `plan_paid_calls` — `2`

#### Scenario: Потолок из настроек режима
- **WHEN** `modes.balanced.max_paid_calls` равен 4, и `fibe do --balanced` потратил на план один вызов
- **THEN** `max_paid_calls` в `report.json` прогона MUST быть `3`
