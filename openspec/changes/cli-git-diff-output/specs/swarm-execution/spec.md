## ADDED Requirements

### Requirement: Исполнитель cli не разрешает git diff заранее
Исполнитель `cli` SHALL NOT передавать `claude` в списке разрешённых инструментов правил о `git diff` ни в одном режиме, с песочницей и без неё: с флагом `--output` эта команда пишет файл по любому пути. В списке запрещённых правил о `git diff` SHALL NOT быть, чтобы читающий `git diff` решала собственная проверка `claude`.

#### Scenario: Списки инструментов
- **WHEN** исполнитель `cli` получает запрос пишущего режима, режима только тестов или режима только чтения, с песочницей или без неё
- **THEN** ни список разрешённых, ни список запрещённых инструментов MUST NOT содержать правил о `git diff`

#### Scenario: Остальные инструменты
- **WHEN** исполнитель `cli` получает запрос режима `implement`, `test_only` или `readonly`
- **THEN** список разрешённых MUST дословно совпадать со списком режима из требования «Файлы секретов закрыты для исполнителя `cli`»; `test_only` получает список `implement`

## MODIFIED Requirements

### Requirement: Файлы секретов закрыты для исполнителя `cli`
`CLIExecutor` SHALL во всех режимах и на любой полосе, с песочницей и без неё, передавать в `--disallowedTools` правила `Read(//**/<имя>)` и `Edit(//**/<имя>)` отдельными аргументами для имён `.env`, `.env.*`, `*.pem`, `*.key`, `id_rsa*`, `id_ed25519*` и `id_ecdsa*`. На остальные разрешённые и запрещённые инструменты эти правила SHALL NOT влиять.

#### Scenario: Запреты в каждом режиме
- **WHEN** собирается вызов `claude` для режимов `implement`, `test_only` и `readonly`, на локальном и на платном профиле, с песочницей и без неё
- **THEN** список `--disallowedTools` MUST содержать все четырнадцать правил, а список `--allowedTools` MUST NOT содержать ни одного из них

#### Scenario: Прежние списки не меняются
- **WHEN** собирается вызов `claude` в режимах `implement` и `test_only` (без песочницы и с ней) и `readonly`
- **THEN** `--allowedTools` MUST дословно совпадать со списком режима: `implement` и `test_only` — `Bash(go *)`, `Bash(gofmt *)`, `Bash(git status*)`, `Bash(ls *)`, `Bash(cat *)`, `Bash(grep *)`, `Bash(rg *)`, `Bash(find *)`, `Bash(head *)`, `Bash(tail *)`, `Bash(wc *)`, `Bash(sed -n *)`; они же в песочнице — тот же список без `go`, `gofmt`, `rg`, `find` и `sed`; `readonly` — `Read`, `Grep`, `Glob`, `Bash(git status*)`, `Bash(ls *)`, `Bash(cat *)`, — а `--disallowedTools` без четырнадцати правил секретов MUST NOT измениться

#### Scenario: Имена те же, что у встроенного исполнителя
- **WHEN** для имён `.env`, `.env.local`, `server.pem`, `tls.key`, `id_rsa`, `id_ed25519.pub`, `id_ecdsa` сопоставляются с шаблонами правил (`*` — любые символы имени файла)
- **THEN** каждое имя MUST подходить хотя бы под один шаблон, а имена `env.go`, `main.go`, `monkey.go` и `identity` MUST NOT подходить ни под один
