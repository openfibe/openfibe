## MODIFIED Requirements

### Requirement: Автоопределение активной модели локального стенда
При наличии профиля локального стенда система SHALL опрашивать `GET /v1/models` перед запуском роя, сопоставлять возвращённый `model_id` с таблицей моделей профиля и выставлять число параллельных воркеров равным `optimal_jobs` этой модели. Если модели нет в таблице, но она совпадает с `model` профиля, а у профиля задан `optimal_jobs`, система SHALL взять `optimal_jobs` профиля.

#### Scenario: Известная модель активна на стенде
- **WHEN** `/v1/models` возвращает `model_id`, описанный в профиле с `optimal_jobs: 3`
- **THEN** планировщик слотов MUST выбрать эту модель как активную локальную и ограничить параллельность роя значением `3`

#### Scenario: Модель профиля без таблицы моделей
- **WHEN** у профиля `model: qwen/q` и `optimal_jobs: 3` без таблицы `models`, и `/v1/models` возвращает `qwen/q`
- **THEN** параллельность роя MUST быть `3`, и предупреждения MUST NOT быть

#### Scenario: Таблица моделей важнее профиля
- **WHEN** у профиля `optimal_jobs: 3`, в таблице `models` у `qwen/q` — `optimal_jobs: 2`, и `/v1/models` возвращает `qwen/q`
- **THEN** параллельность роя MUST быть `2`

#### Scenario: Неизвестная модель активна на стенде
- **WHEN** `/v1/models` возвращает `model_id`, отсутствующий в профиле (нет в таблице `models` и не равен `model` профиля)
- **THEN** система SHALL использовать безопасный лимит `optimal_jobs = 1` и вывести предупреждение с рекомендацией запустить `fibe doctor`, даже если у профиля задан `optimal_jobs`

#### Scenario: Стенд недоступен
- **WHEN** запрос к `/v1/models` завершается ошибкой сети или таймаутом
- **THEN** запуск роя MUST завершиться ошибкой до создания worktree и до расхода платных вызовов

#### Scenario: Ошибка опроса различима
- **WHEN** опрос стенда в `RunTask` или `PlanTask` вернул ошибку `model server http://127.0.0.1:8004 is unavailable: connection refused`, а контекст не отменён
- **THEN** вызов MUST вернуть ошибку без отчёта и плана, для которой `errors.Is(err, run.ErrStandUnavailable)` истинно, `errors.Is` с исходной ошибкой опроса истинно, а текст равен `query local model server: model server http://127.0.0.1:8004 is unavailable: connection refused`; агенты MUST NOT запускаться

#### Scenario: Прерывание во время опроса
- **WHEN** заглушка опроса стенда отменяет контекст и возвращает ошибку
- **THEN** `RunTask` и `PlanTask` MUST вернуть ошибку, для которой `errors.Is(err, context.Canceled)` истинно, а `errors.Is(err, run.ErrStandUnavailable)` ложно

