# Spec Delta

## RENAMED Requirements

- FROM: `### Requirement: Профиль API ведёт только диалог`
- TO: `### Requirement: Роли профиля API`

## MODIFIED Requirements

### Requirement: Роли профиля API
Профиль `kind: api` SHALL NOT писать код роя, планировать и выбирать победителя: если после слияния слоёв его называет `default_local`, `default_paid` или `modes.<режим>.local` либо `modes.<режим>.paid`, загрузка конфига SHALL завершаться ошибкой с именем ключа и профиля; роль, которую не задал ни один ключ и которая берётся первым по имени профилем полосы, SHALL пропускать профили `api`. `modes.<режим>.orchestrator`, `modes.<режим>.reviewers` и оркестратор новых диалогов приложения SHALL принимать профиль `api`.

#### Scenario: Профиль API платной ролью
- **WHEN** общий конфиг задаёт профиль `glm` с `kind: api` и `default_paid: glm`
- **THEN** загрузка MUST вернуть ошибку, содержащую `default_paid` и `glm`

#### Scenario: Профиль API ролью режима
- **WHEN** общий конфиг задаёт профиль `glm` с `kind: api` и `modes.quality.paid: glm`
- **THEN** загрузка MUST вернуть ошибку, содержащую `modes.quality.paid` и `glm`

#### Scenario: Профиль API не берётся ролью по умолчанию
- **WHEN** общий конфиг задаёт профили `basalt` (`local_stand`), `aollama` (`api`, `lane: free`), `glm` (`api`) и `sonnet` (`claude_sub`), а `default_local` и `default_paid` не заданы
- **THEN** загрузка MUST пройти, и у каждого режима бесплатной ролью MUST быть `basalt`, а платной — `sonnet`

#### Scenario: Профиль API оркестратором режима
- **WHEN** общий конфиг задаёт профиль `glm` с `kind: api` и `modes.balanced.orchestrator: glm`
- **THEN** загрузка MUST пройти

#### Scenario: Профиль API ревьюером режима
- **WHEN** общий конфиг задаёт профиль `glm` с `kind: api` и `family: glm`, кандидаты идут на семействе `qwen`, и задано `modes.balanced.reviewers: [glm]`
- **THEN** загрузка MUST пройти
