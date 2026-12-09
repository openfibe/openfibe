## ADDED Requirements

### Requirement: Пути в аргументах команды терминала
`terminal` SHALL до запуска команды проверять как путь каждое слово после имени программы, не начинающееся с `-`, и непустое значение после первого `=` у слова, начинающегося с `-`. Путь вне рабочей копии по правилам требования «Пути инструментов внутри рабочей копии» SHALL давать ошибку `вне рабочей копии`, и команда SHALL NOT запускаться.

#### Scenario: Путь вне рабочей копии
- **WHEN** в корне есть `f.txt`, вне корня есть файл с текстом `outside-content`, и вызваны `cat <абсолютный путь этого файла>`, `head ../<каталог>/<файл>`, `ls /` и `git diff /dev/null <абсолютный путь этого файла>`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `вне рабочей копии` и MUST NOT содержать `outside-content`

#### Scenario: Ссылка наружу
- **WHEN** в корне есть символическая ссылка `link` на файл вне корня с текстом `outside-content`, и вызвана команда `cat link`
- **THEN** результат MUST иметь признак ошибки с текстом `вне рабочей копии` и MUST NOT содержать `outside-content`

#### Scenario: Значение флага
- **WHEN** в корне есть `f.txt`, и вызвана команда `grep --file=<абсолютный путь файла вне корня> f.txt`
- **THEN** результат MUST иметь признак ошибки с текстом `вне рабочей копии`

#### Scenario: Команда не запускается
- **WHEN** белый список содержит `touch`, и вызвана команда `touch <абсолютный путь вне корня>/marker`
- **THEN** результат MUST иметь признак ошибки с текстом `вне рабочей копии`, а файл `marker` MUST NOT появиться

#### Scenario: Пути внутри рабочей копии
- **WHEN** в корне есть `f.txt` с текстом `hello` и `sub/a.txt`, и вызваны `cat f.txt`, `cat <абсолютный путь f.txt>`, `ls sub`, `wc -l f.txt`, `grep -n hello f.txt` и `find . -name *.txt -maxdepth 2`
- **THEN** каждый результат MUST NOT иметь признака ошибки и MUST начинаться с `exit=0`

### Requirement: Пути записи у gofmt в терминале
У команды `gofmt` слова, не начинающиеся с `-`, `terminal` SHALL проверять как пути записи (требование «Запрет записи в .git и через ссылку»): путь в `.git` и путь-ссылка — ошибка, команда SHALL NOT запускаться.

#### Scenario: Запись gofmt в .git
- **WHEN** в корне есть `.git/x.go` с текстом `package  x`, и вызвана команда `gofmt -w .git/x.go`
- **THEN** результат MUST иметь признак ошибки с текстом `запись в .git`, а `.git/x.go` MUST остаться прежним

#### Scenario: Запись gofmt через ссылку
- **WHEN** в корне есть `real.go` с текстом `package  x` и символическая ссылка `alias.go` на него, и вызвана команда `gofmt -w alias.go`
- **THEN** результат MUST иметь признак ошибки с текстом `символическую ссылку`, а `real.go` MUST остаться прежним

#### Scenario: Обычный файл gofmt
- **WHEN** в корне есть `pkg/a.go` с текстом `package  a`, и вызвана команда `gofmt -w pkg/a.go`
- **THEN** результат MUST NOT иметь признака ошибки, а `pkg/a.go` MUST содержать `package a`

### Requirement: Описание терминала называет ограничения аргументов
Описание инструмента `terminal` для модели SHALL называть ограничение путей рабочей копией и недоступность файлов секретов.

#### Scenario: Описание инструмента
- **WHEN** набор инструментов отдаёт описание `terminal` для модели
- **THEN** описание MUST содержать `только внутри рабочей копии` и `файлы секретов недоступны`

### Requirement: Секреты в аргументах команды терминала
`terminal` SHALL отклонять с ошибкой `секрет`, не запуская команду, слово после имени программы, не начинающееся с `-`, если именем файла секрета (требование «Файлы секретов») является последний компонент слова, пути после разрешения символических ссылок либо части слова после последнего `:`. Значение флага (`--флаг=значение`) SHALL проверяться так же, кроме флагов исключения: `--exclude`, `--exclude-dir` и `--glob`/`--iglob` со значением, начинающимся с `!`.

#### Scenario: Чтение секрета
- **WHEN** в корне есть `.env` с текстом `TOKEN=abc`, `cfg/.env.local` и `keys/server.pem`, и вызваны `cat .env`, `head cfg/.env.local`, `grep TOKEN .env`, `tail keys/server.pem` и `wc -c keys/SERVER.PEM`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `секрет` и MUST NOT содержать `abc`

#### Scenario: Ссылка на секрет
- **WHEN** в корне есть `.env` с текстом `TOKEN=abc` и символическая ссылка `notes` на него, и вызвана команда `cat notes`
- **THEN** результат MUST иметь признак ошибки с текстом `секрет` и MUST NOT содержать `abc`

#### Scenario: Секрет в аргументах git
- **WHEN** вызваны `git diff -- .env`, `git show HEAD:.env` и `git show HEAD:cfg/.env.local`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `секрет`

#### Scenario: Секрет в значении флага
- **WHEN** в корне есть `.env` с текстом `TOKEN=abc` и `f.txt`, и вызваны `grep --file=.env f.txt`, `grep -r --include=.env TOKEN .`, `wc --files0-from=.env`, `rg --iglob=.env TOKEN .`, `grep --exclude-from=.env hello f.txt` и `grep --file=!x.pem f.txt`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `секрет` и MUST NOT содержать `abc`

#### Scenario: Ссылка на секрет в значении флага
- **WHEN** в корне есть `.env` с текстом `TOKEN=abc`, символическая ссылка `notes` на него и `f.txt`, и вызвана команда `grep --file=notes f.txt`
- **THEN** результат MUST иметь признак ошибки с текстом `секрет`

#### Scenario: Флаг исключения с именем секрета
- **WHEN** в корне есть `f.txt` с текстом `hello`, и вызваны `grep --exclude=.env -n hello f.txt` и `grep --exclude-dir=.env -n hello f.txt`
- **THEN** каждый результат MUST NOT иметь признака ошибки и MUST содержать `hello`

#### Scenario: Исключающий шаблон rg
- **WHEN** вызваны команды `rg --iglob=!*.pem hello .` и `rg --glob=!*.key hello .`
- **THEN** каждый результат MUST NOT содержать текста `секрет`

### Requirement: Поиск в терминале пропускает секреты
`terminal` SHALL добавлять к командам `grep` и `rg` исключения файлов секретов (требование «Файлы секретов», без учёта регистра имени) после аргументов модели, а при слове `--` — перед ним, так что флаги модели их не отменяют; первое исключение SHALL повторяться дважды: последний флаг модели без значения забирает следующее слово себе.

#### Scenario: Рекурсивный grep
- **WHEN** в корне есть `.env` (`TOKEN=abc`), `cfg/.env.local` (`TOKEN=def`), `keys/server.pem` (`TOKEN=ghi`), `id_rsa` (`TOKEN=jkl`), `up/X.KEY` (`TOKEN=mno`), символическая ссылка `notes` на `.env` и `a.txt` (`TOKEN=public`), и вызваны команды `grep -r TOKEN .` и `grep -r -e TOKEN -- .`
- **THEN** каждый результат MUST NOT иметь признака ошибки, MUST содержать `public` и MUST NOT содержать `abc`, `def`, `ghi`, `jkl` и `mno`

#### Scenario: Поиск в песочнице
- **WHEN** набор создан в режиме песочницы, и вызваны `grep -r TOKEN .`, `rg TOKEN .` и `cat notes.txt`
- **THEN** аргументы `grep`, переданные в контейнер, MUST начинаться с `-r`, `TOKEN`, `.` и оканчиваться исключениями файлов секретов; аргументы `rg` MUST начинаться с `--no-config`, `TOKEN`, `.` и оканчиваться исключениями; `cat` MUST получить только `notes.txt`

#### Scenario: Исключения перед разделителем
- **WHEN** набор создан в режиме песочницы, и вызвана команда `grep -r -e TOKEN -- .`
- **THEN** аргументы, переданные в контейнер, MUST начинаться с `-r`, `-e`, `TOKEN`, оканчиваться `--`, `.`, а исключения MUST стоять между ними

#### Scenario: Флаг модели не отменяет исключения
- **WHEN** в корне те же файлы, что в сценарии «Рекурсивный grep», и вызваны `grep -r --include=* TOKEN .`, `grep -r --include=* -e TOKEN -- .` и, если `rg` установлен, `rg --hidden --iglob=* TOKEN .`
- **THEN** каждый результат MUST содержать `public` и MUST NOT содержать `abc`, `def`, `ghi`, `jkl` и `mno`

#### Scenario: Висячий флаг модели
- **WHEN** в корне те же файлы, что в сценарии «Рекурсивный grep», и вызваны `grep -r TOKEN . --label`, `grep -r TOKEN . --exclude-dir`, `grep -r -e TOKEN . -e`, `grep -r -e TOKEN --label -- .` и, если `rg` установлен, `rg --hidden -e TOKEN . -e`
- **THEN** каждый результат MUST содержать `public` и MUST NOT содержать `abc`, `def`, `ghi`, `jkl` и `mno`

#### Scenario: Поиск rg
- **WHEN** `rg` установлен, в корне те же файлы, и вызвана команда `rg --hidden --no-ignore TOKEN .`
- **THEN** результат MUST NOT иметь признака ошибки, MUST содержать `public` и MUST NOT содержать `abc`, `def`, `ghi`, `jkl` и `mno`

#### Scenario: Файл с похожим именем
- **WHEN** в корне есть `envoy.txt` с текстом `TOKEN=envoy` и `keys.txt` с текстом `TOKEN=keys`, и вызвана команда `grep -r TOKEN .`
- **THEN** результат MUST содержать `envoy` и `keys`

### Requirement: Настройки пользователя не меняют поиск в терминале
`rg` SHALL получать первым аргументом `--no-config`. Команда на машине SHALL запускаться без переменной окружения `POSIXLY_CORRECT`; остальные переменные сохраняются.

#### Scenario: Остальное окружение сохраняется
- **WHEN** в окружении процесса задана `GOFLAGS=-tags=tpmark`, и вызвана команда `go env GOFLAGS`
- **THEN** результат MUST содержать `tpmark`

#### Scenario: Переменная POSIXLY_CORRECT
- **WHEN** в окружении процесса задана `POSIXLY_CORRECT=1`, в корне те же файлы, и вызвана команда `grep -r TOKEN .`
- **THEN** результат MUST содержать `public` и MUST NOT содержать `abc`, `def`, `ghi`, `jkl` и `mno`

#### Scenario: Конфиг rg пользователя
- **WHEN** `rg` установлен, переменная `RIPGREP_CONFIG_PATH` указывает на файл со строкой `--follow`, в корне те же файлы, и вызвана команда `rg --hidden TOKEN .`
- **THEN** результат MUST содержать `public` и MUST NOT содержать `abc`

## MODIFIED Requirements

### Requirement: Опасные флаги разрешённых команд
`terminal` SHALL отклонять (`команда не разрешена`) у `find` слова `-exec`, `-execdir`, `-ok`, `-okdir`, `-delete`, `-fprint`, `-fprint0`, `-fprintf`, `-fls`; у `rg` — слово с префиксом `--pre` или `--hostname-bin`; у `git` — слово с префиксом `--output` и слово `--no-index` (сравнение произвольных файлов и каталогов мимо проверки секретов): они исполняют команды, пишут или читают в обход правил. Поиск с переходом по символическим ссылкам SHALL отклоняться так же: у `grep` — `--dereference-recursive` и его сокращения от `--de` (их принимает GNU grep) и короткий флаг с буквой `R` или `S`, у `rg` — `--follow` и короткий флаг с буквой `L`.

#### Scenario: Флаг, исполняющий или пишущий
- **WHEN** в корне есть файл `pkg/a.go`, и вызваны `find . -delete`, `find . -exec rm {} +`, `rg --pre=sh x` и `git diff --output=pkg/a.go`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена`, а `pkg/a.go` MUST остаться прежним

#### Scenario: Сравнение мимо индекса
- **WHEN** в корне есть `cfg/.env.local` с текстом `TOKEN=def` и пустой каталог `empty`, и вызвана команда `git diff --no-index cfg empty`
- **THEN** результат MUST иметь признак ошибки с текстом `команда не разрешена` и MUST NOT содержать `def`

#### Scenario: Поиск с переходом по ссылкам
- **WHEN** в корне есть `.env` с текстом `TOKEN=abc` и символическая ссылка `notes` на него, и вызваны `grep -R TOKEN .`, `grep -rnS TOKEN .`, `grep --dereference-recursive TOKEN .`, `grep --deref TOKEN .`, `grep --de TOKEN .`, `rg -L TOKEN .`, `rg -nL TOKEN .` и `rg --follow TOKEN .`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена` и MUST NOT содержать `abc`

#### Scenario: Обычные флаги поиска
- **WHEN** в корне есть `f.txt` с текстом `hello`, и вызваны `grep -rn hello .`, `grep -L nope f.txt`, `grep --recursive hello .` и `grep -rn -e --debug .`
- **THEN** каждый результат MUST NOT иметь признака ошибки
