## ADDED Requirements

### Requirement: Подпроект `fibe run`
`fibe run` SHALL принимать `--project <каталог>`: набор и гейт берутся из этого подпроекта (см. `project-toolchain`), `--pkgs` отсчитываются от его каталога. Каталог не из списка подпроектов или `--project` вместе с ключом `toolchain` SHALL быть ошибкой до создания рабочих копий. При нескольких подпроектах без `--project` ошибка SHALL перечислять подпроекты и называть `--project`.

#### Scenario: Запуск в подпроекте
- **WHEN** подпроекты `frontend` (`node`) и `svc/api` (`go`), и вызван `fibe run --project svc/api --pkgs ./handler`
- **THEN** гейт MUST выполнять в каталоге `svc/api` сборку и тесты `./handler`

#### Scenario: Подпроект рядом с манифестом в корне
- **WHEN** в корне отслеживается `go.mod`, глубже — `web/package.json`, и вызван `fibe run --project web`
- **THEN** гейт MUST выполнять `npm test` в каталоге `web`

#### Scenario: Подпроект не выбран
- **WHEN** подпроекты `frontend` и `svc/api`, и `fibe run` вызван без `--project`
- **THEN** команда MUST завершиться ошибкой, называющей `--project`, `frontend` и `svc/api`, до создания рабочих копий
