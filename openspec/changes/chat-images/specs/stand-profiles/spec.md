## ADDED Requirements

### Requirement: Поле профиля `images`
Профиль SHALL принимать необязательное поле `images: true|false`: принимает ли его модель картинки на вход. Значение, отличное от `true` и `false`, SHALL давать ошибку загрузки с именем профиля. Без поля признак SHALL определяться так:
- у `local_stand` — по `architecture.input_modalities` активной модели в ответе `/v1/models`: есть `image` — принимает, список без `image` — не принимает, списка нет — принимает;
- у профиля, который запускает `claude`, — принимает;
- у `api` — принимает.

#### Scenario: Явный запрет
- **WHEN** профиль `glm` с `kind: api` задаёт `images: false`
- **THEN** загрузка MUST пройти, и модель `glm` MUST считаться не принимающей картинки

#### Scenario: Неверное значение
- **WHEN** профиль `basalt` задаёт `images: maybe`
- **THEN** загрузка MUST вернуть ошибку, содержащую `basalt` и `images`

#### Scenario: Стенд сообщает картинки
- **WHEN** профиль `basalt` без поля `images`, а `/v1/models` называет активную модель с `input_modalities: ["text", "image"]`
- **THEN** модель `basalt` MUST считаться принимающей картинки

#### Scenario: Стенд без картинок
- **WHEN** профиль `basalt` без поля `images`, а `/v1/models` называет активную модель с `input_modalities: ["text"]`
- **THEN** модель `basalt` MUST считаться не принимающей картинки

#### Scenario: Поле важнее стенда
- **WHEN** профиль `basalt` задаёт `images: false`, а стенд сообщает `input_modalities: ["text", "image"]`
- **THEN** модель `basalt` MUST считаться не принимающей картинки
