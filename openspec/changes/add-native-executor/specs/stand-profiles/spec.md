## ADDED Requirements

### Requirement: Поле профиля `executor`
Профиль SHALL принимать поле `executor` со значениями `cli` (по умолчанию, также пустое) и `native`. Иное значение и `native` при `kind`, отличном от `local_stand`, SHALL давать ошибку загрузки конфига с именем профиля.

#### Scenario: Нативный локальный профиль
- **WHEN** профиль `basalt` с `kind: local_stand` задаёт `executor: native`
- **THEN** загрузка MUST пройти, а `Profile.Executor` MUST быть `native`

#### Scenario: Неизвестный исполнитель
- **WHEN** профиль `basalt` задаёт `executor: llama`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `executor`

#### Scenario: Нативный подписочный профиль
- **WHEN** профиль `claude-sonnet` с `kind: claude_sub` задаёт `executor: native`
- **THEN** загрузка MUST вернуть ошибку, содержащую `claude-sonnet`
