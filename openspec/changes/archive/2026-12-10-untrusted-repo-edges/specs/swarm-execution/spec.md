## MODIFIED Requirements

### Requirement: Платная эскалация `escalate(1)` после провала `repair(1)`
Если в режиме `--balanced` или `--quality` локальный рой и `repair(1)` не дали принятого решения и платный кандидат роя не принят (требование «Платный кандидат роя как готовая эскалация»), система SHALL выполнить ровно одну попытку эскалации на платном профиле в чистом `worktree` от `frozenBase` со сводкой предыдущих ошибок, проверить заморозку тестов (`DQ_TEST_TAMPERED`) и запустить гейт. Если бюджет ещё позволяет платный вызов, но всех локальных кандидатов и кандидата `repair(1)`, когда дожим его дал, отклонили из-за файла под фильтром git, система SHALL NOT запускать эту попытку и SHALL записать причину в поле `escalation_skipped` отчёта и в сводку `fibe run`.

#### Scenario: Успешная эскалация в `--balanced`
- **WHEN** все локальные кандидаты и `repair(1)` не прошли гейт или не приняты судьёй в режиме `--balanced`, а лимит `MaxPaidCalls` позволяет ещё 1 платный вызов
- **THEN** система MUST запустить 1 попытку на платном профиле, при зелёном гейте и целых замороженных тестах собрать ветку `fibe/<task-id>`, выставить `Status = READY_FOR_REVIEW`, `Escalated = true` и `AuthorFamily = <paid.family>`

#### Scenario: Запрет эскалации в `--cheap`
- **WHEN** локальный рой и `repair(1)` не справились в режиме `--cheap`
- **THEN** система MUST NOT запускать платную эскалацию (`Escalated = false`, `PaidCalls = 0`) и MUST вернуть `Status = NEEDS_HUMAN`

#### Scenario: Не более одной эскалации на задачу
- **WHEN** попытка эскалации не проходит гейт или нарушает `Hash Lock`
- **THEN** система MUST немедленно остановиться со статусом `NEEDS_HUMAN`, `Escalated = true` и MUST NOT запускать повторную эскалацию

#### Scenario: Жёсткий потолок `MaxPaidCalls`
- **WHEN** до запуска `escalate(1)` счётчик `PaidCalls` уже достиг `MaxPaidCalls`
- **THEN** система MUST НЕ выполнять платный вызов эскалации и MUST вернуть `Status = NEEDS_HUMAN`

#### Scenario: Все отвергнуты из-за фильтра git
- **WHEN** в режиме `--balanced` каждый локальный кандидат и дожим, если он дал кандидата, изменили в изолированном снимке файл под фильтром git и получили `DQ_DIFF_FAILED`
- **THEN** система MUST NOT делать платный вызов и MUST вернуть `Status = NEEDS_HUMAN`, `Escalated = false`, `PaidCalls = 0`, а `escalation_skipped` в `report.json` и строка `escalate(1): skipped` в сводке `fibe run` MUST называть причину

#### Scenario: Из-за фильтра отвергнуты не все
- **WHEN** хотя бы один локальный кандидат или дожим не прошёл по другой причине
- **THEN** эскалация MUST идти, как обычно, а поля `escalation_skipped` в отчёте MUST NOT быть
