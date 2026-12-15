## ADDED Requirements

### Requirement: Исполнитель локального профиля в форме
Форма локального профиля SHALL показывать пустое поле `executor` как «Default (Native loop)», а у профиля со своей программой (`program`) — «Default (Claude Code)», и предлагать «Native loop» и «Claude Code» явным выбором. Сохранение с выбором по умолчанию SHALL NOT записывать поле `executor`.

#### Scenario: Новый локальный профиль
- **WHEN** пользователь добавляет локальный профиль и не меняет исполнителя
- **THEN** форма MUST показывать «Default (Native loop)», а сохранённый профиль MUST NOT содержать `executor`

#### Scenario: Профиль со своей программой
- **WHEN** пользователь открывает локальный профиль с `program` и без `executor`
- **THEN** форма MUST показывать «Default (Claude Code)»
