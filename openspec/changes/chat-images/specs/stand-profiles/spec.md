## ADDED Requirements

### Requirement: Поле профиля `images`
Профиль SHALL принимать необязательное поле `images: true|false`: принимает ли его модель картинки на вход. Значение, отличное от `true` и `false`, SHALL давать ошибку загрузки с именем профиля. Без поля профиль Claude (`kind: claude_sub` или `cli_template` с программой `claude`) и профиль `api` SHALL считаться принимающими картинки, а `local_stand` — по требованию «Признак картинок стенда».

#### Scenario: Явный запрет
- **WHEN** профиль `glm` с `kind: api`, `base_url: https://api.z.ai/api/anthropic` и `model: glm-5` задаёт `images: false`
- **THEN** загрузка MUST пройти, и модель `glm` MUST считаться не принимающей картинки

#### Scenario: Неверное значение
- **WHEN** профиль `basalt` задаёт `images: maybe`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `images`

### Requirement: Признак картинок стенда
Профиль `local_stand` без поля `images` SHALL считаться принимающим картинки по полю `architecture.input_modalities` активной модели (элемент `data[0]` ответа `/v1/models`): есть `image` — принимает, список без `image` — не принимает. Если поля нет или запрос не удался, профиль SHALL считаться принимающим: недоступность стенда сообщит сам ход.

#### Scenario: Стенд сообщает картинки
- **WHEN** профиль `basalt` без поля `images`, а элемент `data[0]` ответа `/v1/models` содержит `architecture.input_modalities: ["text", "image"]`
- **THEN** модель `basalt` MUST считаться принимающей картинки

#### Scenario: Стенд без картинок
- **WHEN** профиль `basalt` без поля `images`, а элемент `data[0]` ответа `/v1/models` содержит `architecture.input_modalities: ["text"]`
- **THEN** модель `basalt` MUST считаться не принимающей картинки

#### Scenario: Поле важнее стенда
- **WHEN** профиль `basalt` задаёт `images: false`, а стенд сообщает `architecture.input_modalities: ["text", "image"]`
- **THEN** модель `basalt` MUST считаться не принимающей картинки

#### Scenario: Стенд не сообщает
- **WHEN** профиль `basalt` без поля `images`, а элемент `data[0]` ответа `/v1/models` не содержит `architecture`
- **THEN** модель `basalt` MUST считаться принимающей картинки
