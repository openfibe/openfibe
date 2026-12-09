## ADDED Requirements

### Requirement: Подкоманды go в терминале
В режимах `implement` и `test_only` белый список `terminal` SHALL разрешать у `go` только подкоманды `build`, `clean`, `doc`, `env`, `fix`, `fmt`, `generate`, `help`, `list`, `mod`, `run`, `test`, `version`, `vet` и `work`. Другое второе слово и `go` без подкоманды SHALL давать ошибку `команда не разрешена`; программа SHALL NOT запускаться.

#### Scenario: Запрещённая подкоманда
- **WHEN** набор создан в режиме песочницы, и вызваны `go get example.com/x`, `go install ./...`, `go telemetry on`, `go bug`, `go tool pprof cpu.out`, `go` и `go -C sub get example.com/x`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Разрешённая подкоманда
- **WHEN** набор создан в режиме песочницы, и для каждой из пятнадцати подкоманд вызвана команда `go <подкоманда>`
- **THEN** каждый результат MUST NOT иметь признака ошибки, и в контейнер MUST уйти `go` с этой подкомандой

#### Scenario: Режим test_only
- **WHEN** набор создан в режиме `test_only`, и вызваны `go get example.com/x` и `go install ./...`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена`

### Requirement: Флаги go, меняющие машину пользователя
`terminal` SHALL отклонять (`команда не разрешена`), не запуская программу, команду `go env` с флагом `w` или `u`, `go clean` — с флагом `i`, `cache`, `modcache`, `testcache` или `fuzzcache`, `go doc` — с флагом `http`. Флагом SHALL считаться любое слово после подкоманды с таким именем целиком: с одним или двумя дефисами, со значением после `=` или без него; слово без дефиса — не флаг.

#### Scenario: Запись настроек go
- **WHEN** набор создан в режиме песочницы, и вызваны `go env -w GOPROXY=direct`, `go env --w GOPROXY=direct`, `go env -w=true GOFLAGS=-x`, `go env -u GOPROXY` и `go env -json --u=true GOPROXY`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Очистка кэшей
- **WHEN** набор создан в режиме песочницы, и вызваны `go clean -modcache`, `go clean --modcache`, `go clean -modcache=true`, `go clean -cache`, `go clean -testcache`, `go clean -fuzzcache`, `go clean -i ./...`, `go clean -n -r -cache` и `go clean -- -modcache`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Сервер документации
- **WHEN** набор создан в режиме песочницы, и вызваны `go doc -http` и `go doc --http=:6060 fmt`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Обычные флаги go
- **WHEN** набор создан в режиме песочницы, и вызваны `go env GOOS`, `go env -json`, `go clean`, `go clean -n -x ./...`, `go clean -installsuffix=x ./...`, `go clean cache`, `go doc -all fmt`, `go run ./cmd/x -http=:8080`, `go list -u -m all`, `go build -modcacherw ./...` и `go test -i ./...`
- **THEN** каждый результат MUST NOT иметь признака ошибки, и каждая команда MUST уйти в контейнер со своими словами

### Requirement: Флаги go при своём белом списке
Запрет флагов из требования «Флаги go, меняющие машину пользователя» SHALL действовать и тогда, когда белый список задан при создании набора; команда `go`, второе слово которой начинается с `-`, SHALL отклоняться (`команда не разрешена`): флаг перед подкомандой скрыл бы её от проверки.

#### Scenario: Свой белый список с go
- **WHEN** набор создан в режиме песочницы с белым списком `go`, и вызваны `go env -w GOPROXY=direct`, `go clean -modcache`, `go -C sub env -w GOPROXY=direct` и `go -C sub clean -modcache`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Свой белый список разрешает подкоманды
- **WHEN** набор создан в режиме песочницы с белым списком `go`, и вызвана команда `go tool cover -func=c.out`
- **THEN** результат MUST NOT иметь признака ошибки, и команда MUST уйти в контейнер

### Requirement: go в терминале без сети
Команда `terminal` на машине пользователя SHALL запускаться с переменными `GOPROXY=off`, `GONOPROXY=none` и `GOSUMDB=off` поверх окружения процесса: `go` не скачивает модули и не обращается к базе контрольных сумм.

#### Scenario: Переменные go перекрывают окружение процесса
- **WHEN** в окружении процесса заданы `GOPROXY=https://proxy.example`, `GONOPROXY=corp.example` и `GOSUMDB=sum.example`, и вызвана команда `go env GOPROXY GONOPROXY GOSUMDB`
- **THEN** результат MUST начинаться с `exit=0`, MUST содержать строки `off`, `none`, `off` в этом порядке и MUST NOT содержать `example`

### Requirement: Пути записи у go в терминале
У команды `go` слова после подкоманды и значения флагов `terminal` SHALL проверять как пути записи (требование «Запрет записи в .git и через ссылку»): путь в `.git` и путь-ссылка — ошибка, команда SHALL NOT запускаться. Слово-подкоманда как путь SHALL NOT проверяться. У `gofmt` как пути записи SHALL проверяться и значения флагов. У остальных команд чтение по ссылке внутри корня SHALL оставаться разрешённым.

#### Scenario: Запись go в .git
- **WHEN** набор создан в режиме песочницы, и вызваны `go build -o .git/hooks/pre-commit ./cmd/x`, `go build -o=.git/hooks/pre-commit ./cmd/x`, `go test -coverprofile=.git/c.out ./...`, `go test -coverprofile .GIT/c.out ./...`, `go build -o sub/.git/x ./cmd/x` и `gofmt -cpuprofile=.git/p.out a.go`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `запись в .git запрещена`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Запись go через ссылку
- **WHEN** набор создан в режиме песочницы, в корне есть `a.txt` и символическая ссылка `link` на него, и вызваны `go build -o link ./cmd/x`, `go test -coverprofile=link ./...` и `gofmt -cpuprofile=link a.txt`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `символическую ссылку`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Обычные пути go
- **WHEN** набор создан в режиме песочницы, и вызваны `go build -o bin/x ./cmd/x`, `go test -coverprofile=c.out -run=TestA ./...` и `go vet ./...`
- **THEN** каждый результат MUST NOT иметь признака ошибки, и каждая команда MUST уйти в контейнер

#### Scenario: Ссылка с именем подкоманды
- **WHEN** набор создан в режиме песочницы, в корне есть каталог `out` и символические ссылки `build` и `test` на него, и вызваны `go build ./...` и `go test ./...`
- **THEN** каждый результат MUST NOT иметь признака ошибки, и каждая команда MUST уйти в контейнер

#### Scenario: Чтение по ссылке другими командами
- **WHEN** в корне есть `a.txt` с текстом `hello` и символическая ссылка `link` на него, и вызваны `cat link` и `grep --file=link a.txt`
- **THEN** каждый результат MUST NOT иметь признака ошибки и MUST содержать `hello`

### Requirement: Вложенные значения флагов в терминале
Значение флага (`-флаг=значение`) `terminal` SHALL делить по знаку `=` и проверять каждую непустую часть как путь и как имя файла секрета — теми же правилами, что и значение целиком: флаги компилятора и линковщика передаются цепочкой (`-ldflags=-cpuprofile=<путь>`).

#### Scenario: Путь во вложенном значении
- **WHEN** набор создан в режиме песочницы, `<вне>` — абсолютный путь вне рабочей копии, и вызваны `go build -gcflags=-cpuprofile=<вне> ./...`, `go build -ldflags=-o=<вне> ./...`, `go build -ldflags=-o=<вне>=x ./...` и `go mod edit -replace=example.com/x=../other`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `вне рабочей копии`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Запись в .git во вложенном значении
- **WHEN** набор создан в режиме песочницы, и вызвана команда `go build -ldflags=-cpuprofile=.git/hooks/x ./...`
- **THEN** результат MUST иметь признак ошибки с текстом `запись в .git запрещена`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Секрет во вложенном значении
- **WHEN** набор создан в режиме песочницы, и вызвана команда `go build -gcflags=-embedcfg=.env ./...`
- **THEN** результат MUST иметь признак ошибки с текстом `секрет`, и в контейнер MUST NOT уйти ни одна команда

#### Scenario: Обычные вложенные значения
- **WHEN** набор создан в режиме песочницы, и вызваны `go build -ldflags=-X=main.version=1.2 ./...`, `go build -gcflags=all=-N ./...` и `grep --exclude=.env -n hello f.txt`
- **THEN** каждый результат MUST NOT иметь признака ошибки, и каждая команда MUST уйти в контейнер

### Requirement: Путь /dev/null в терминале
Слово и часть значения флага, равные `/dev/null`, `terminal` SHALL пропускать без проверки пути: `go build -o /dev/null` — обычная проверка сборки без следа в рабочей копии.

#### Scenario: Сборка в /dev/null
- **WHEN** набор создан в режиме песочницы, и вызваны `go build -o /dev/null ./...` и `go test -coverprofile=/dev/null ./...`
- **THEN** каждый результат MUST NOT иметь признака ошибки, и каждая команда MUST уйти в контейнер

#### Scenario: Похожие пути
- **WHEN** набор создан в режиме песочницы, и вызваны `go build -o /dev/null/x ./...`, `go test -coverprofile=/dev/null/x ./...` и `cat /dev/zero`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `вне рабочей копии`

### Requirement: Описание терминала называет ограничения go
Описание инструмента `terminal` для модели SHALL называть, что `go` работает без сети и что `go get` и `go install` недоступны.

#### Scenario: Текст описания
- **WHEN** запрошены описания инструментов набора в режиме `implement`
- **THEN** описание `terminal` MUST содержать `без сети`, `go get` и `go install`

## MODIFIED Requirements

### Requirement: Ограничения команды терминала
Команда с `;`, `&`, `|`, `` ` ``, `$(`, `>`, `<` или переводом строки SHALL давать ошибку `композиция`; слово с `'`, `"`, `\` или `$` — ошибку `шелл`. Первое слово (у `git` и `go` — и подкоманда) SHALL входить в белый список (свой у режима или заданный при создании набора), иначе — `команда не разрешена`.

#### Scenario: Запрещённая команда
- **WHEN** в корне есть файл `pkg/a.go`, и `terminal` вызван с командой `git commit -m x` или `rm -rf pkg`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена`, а `pkg/a.go` MUST остаться прежним

#### Scenario: Композиция команд
- **WHEN** в корне есть файл `pkg/a.go`, и `terminal` вызван с командой `go vet ./... ; rm -rf pkg` или `ls > pkg/a.go`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `композиция`, а `pkg/a.go` MUST остаться прежним

#### Scenario: Кавычки и подстановки
- **WHEN** в корне есть файл `sub/a.txt`, и вызваны `find sub '-delete'`, `find sub -de\lete`, `find sub ${IFS}-delete` и `cat ${HOME} sub/a.txt`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `шелл`, а `sub/a.txt` MUST остаться
