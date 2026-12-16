# run-modes Specification

## Purpose
Настраиваемое содержание режимов `cheap`, `balanced` и `quality`: какие модели работают, сколько кандидатов и какой потолок платных вызовов. Действует одинаково в `fibe` и в приложении.

## Requirements

### Requirement: Параметры режима
Общий конфиг SHALL принимать необязательный раздел `modes` с параметрами каждого режима: профиль кандидатов, платный профиль, планировщик (`planner`), судья (`judge`, только у `balanced` и `quality`), число локальных кандидатов (1–3, по числу ракурсов), потолок платных вызовов `fibe do` (4–8: три попытки планировщика и хотя бы один вызов прогону; у `cheap` не задаётся), зонды (`auto` или `always`, только у `balanced`), профиль оркестратора, ревьюеры итогового патча (`reviewers`, от одного до трёх профилей, только у `balanced` и `quality`). Незаданные `planner` и `judge` SHALL означать платный профиль режима. Остальные незаданные параметры SHALL иметь прежнее значение.

#### Scenario: Раздела нет
- **WHEN** в конфиге нет раздела `modes`
- **THEN** `fibe run`, `fibe do` и `fibe bench` MUST вести себя как прежде: 2 / 3 / 3 локальных кандидата и потолки `fibe do` 1 / 5 / 8

#### Scenario: Другая платная модель для quality
- **WHEN** `modes.quality.paid` называет профиль `claude-opus`, `judge` и `planner` не заданы, а `default_paid` — `claude-sonnet`
- **THEN** планировщик, судья, автор зондов, платный кандидат и эскалация прогона `--quality` MUST работать на `claude-opus`, а прогон `--balanced` — на `claude-sonnet`

#### Scenario: Потолок у fibe run
- **WHEN** `modes.balanced.max_paid_calls` равен 4
- **THEN** потолок `fibe do --balanced` MUST быть 4 вместе с планировщиком, а `fibe run --balanced` — 3

#### Scenario: Диагностика cheap
- **WHEN** `modes.cheap.local` называет не `default_local`, и выполнена `fibe doctor --cheap`
- **THEN** диагностика MUST проверять профиль режима

#### Scenario: Повторный выбор
- **WHEN** прогон `--quality` закончился `JUDGE_UNAVAILABLE`, и выполнена `fibe select`
- **THEN** судьёй MUST быть судья режима `quality`: профиль `judge`, а без него — платный

#### Scenario: Ревьюеры режима
- **WHEN** `modes.quality.reviewers` — `[glm, gemini]`, а у `balanced` параметра нет
- **THEN** у прогона `--quality` MUST быть два ревьюера в этом порядке, а у прогона `--balanced` — ни одного

#### Scenario: Пустой список ревьюеров
- **WHEN** `modes.balanced.reviewers` — пустой список
- **THEN** загрузка MUST пройти, а прогон MUST вести себя как без этого параметра

#### Scenario: GPT судит, Claude пишет
- **WHEN** `modes.quality` задаёт `paid: opus`, `planner: gpt` и `judge: gpt`, и выполнен `fibe do --quality`
- **THEN** планировщик и судья, в том числе судья `repair`, MUST работать на `gpt`, а автор зондов, платный кандидат, эскалация и платная попытка автора тестов — на `opus`

#### Scenario: Планировщик у cheap
- **WHEN** `modes.cheap.planner` — `gpt`, и выполнен `fibe do --cheap`
- **THEN** планировщик MUST работать на `gpt`

#### Scenario: Роль без отдельного профиля
- **WHEN** у режима задан `judge`, но не `planner`
- **THEN** планировщик MUST работать на платном профиле режима

### Requirement: Флаги сильнее режима
Флаги `-n` и `--probes` SHALL быть сильнее параметров режима.

#### Scenario: Флаг сильнее режима
- **WHEN** `modes.balanced.candidates` равен 2, и выполнена `fibe run --balanced -n 3`
- **THEN** MUST быть запущены три локальных кандидата

### Requirement: Режим не ослабляет гарантии
Загрузка конфига SHALL отказывать, называя режим и поле, если режим нарушает инварианты: платный профиль у кандидатов, одно семейство у кандидатов и платного профиля или судьи, `judge` или `planner` не из платной полосы либо вида `api`, неизвестный профиль, число вне пределов, параметр, которого у режима нет. У `cheap` платный профиль SHALL использоваться только планировщиком, и только если `planner` не задан. Число эскалаций, обязательность судьи и протокол `RED → GREEN` SHALL NOT настраиваться.

#### Scenario: Одно семейство
- **WHEN** профиль кандидатов и платный профиль режима имеют одно семейство
- **THEN** загрузка MUST вернуть ошибку с именем режима и обоих профилей

#### Scenario: Раздел в конфиге репозитория
- **WHEN** `modes` задан в `.fibe/profiles.yaml` репозитория
- **THEN** загрузка MUST вернуть ошибку: раздел допустим только в общем конфиге

#### Scenario: Прежняя версия fibe
- **WHEN** конфиг с разделом `modes` читает версия `fibe`, которая его не знает
- **THEN** она MUST работать с прежними значениями режимов

#### Scenario: Ревьюеры у cheap
- **WHEN** задан `modes.cheap.reviewers`
- **THEN** загрузка MUST вернуть ошибку, содержащую `modes.cheap.reviewers`

#### Scenario: Судья семейства кандидатов
- **WHEN** `modes.balanced.judge` называет профиль того же семейства, что профиль кандидатов
- **THEN** загрузка MUST вернуть ошибку с именем режима и обоих профилей

#### Scenario: Бесплатный судья
- **WHEN** `modes.balanced.judge` или `modes.balanced.planner` называет профиль с `lane: free`
- **THEN** загрузка MUST вернуть ошибку, содержащую имя параметра и `paid`

#### Scenario: Профиль API судьёй
- **WHEN** `modes.quality.judge` называет профиль `kind: api`
- **THEN** загрузка MUST вернуть ошибку, содержащую `modes.quality.judge` и имя профиля

#### Scenario: Судья у cheap
- **WHEN** задан `modes.cheap.judge`
- **THEN** загрузка MUST вернуть ошибку, содержащую `modes.cheap.judge`

### Requirement: Действующие параметры видны в результатах
`report.json` и `bench.json` SHALL содержать действующие параметры режима; в бенче ревьюеры не действуют, и `bench.json` их SHALL NOT содержать. `fibe bench compare` при разных параметрах SHALL печатать предупреждение с отличиями и продолжать сравнение; при их отсутствии в старом файле SHALL работать как прежде.

#### Scenario: Разные параметры
- **WHEN** эталон прогнан с тремя кандидатами, а текущий результат — с двумя при том же ползунке
- **THEN** сравнение MUST выполниться и MUST назвать это отличие

#### Scenario: Ревьюеры в отчёте прогона
- **WHEN** прогон `--balanced` идёт с `modes.balanced.reviewers: [glm]`
- **THEN** `mode.reviewers` в `report.json` MUST быть `["glm"]`

### Requirement: Проверка ревьюеров при загрузке
Загрузка конфига SHALL отказывать, называя режим и профиль, если в `reviewers` больше трёх профилей, профиль неизвестен или не задаёт `family`, два ревьюера одного семейства либо ревьюер одного семейства с профилем кандидатов режима. Семейства SHALL сравниваться без учёта регистра. Совпадение с семейством платного профиля SHALL допускаться.

#### Scenario: Два ревьюера одного семейства
- **WHEN** `modes.balanced.reviewers` — `[glm, glm-air]`, и у обоих `family: glm`
- **THEN** загрузка MUST вернуть ошибку, содержащую `modes.balanced.reviewers`, `glm-air` и семейство `glm`

#### Scenario: Ревьюер семейства кандидатов
- **WHEN** кандидаты `balanced` идут на профиле семейства `qwen`, а ревьюер задаёт `family: Qwen`
- **THEN** загрузка MUST вернуть ошибку, содержащую `modes.balanced.reviewers` и имя ревьюера

#### Scenario: Ревьюер без семейства
- **WHEN** профиль `router` с `kind: api` не задаёт `family` и назначен ревьюером
- **THEN** загрузка MUST вернуть ошибку, содержащую `router` и `family`

#### Scenario: Четыре ревьюера
- **WHEN** `modes.quality.reviewers` называет четыре профиля разных семейств
- **THEN** загрузка MUST вернуть ошибку, содержащую `modes.quality.reviewers` и предел 3

#### Scenario: Неизвестный профиль
- **WHEN** `modes.quality.reviewers` называет профиль, которого нет в конфиге
- **THEN** загрузка MUST вернуть ошибку, содержащую `modes.quality.reviewers` и имя профиля

#### Scenario: Семейство платного профиля
- **WHEN** платный профиль `balanced` и ревьюер `opus` оба семейства `claude`, а кандидаты — семейства `qwen`
- **THEN** загрузка MUST пройти
