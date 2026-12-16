# Design

## 1. Состояние git: `gitx.StateOf(ctx, dir) (State, error)`

`StateMissing` (программы нет), `StateOutside` (вне репозитория), `StateEmpty` (коммитов нет), `StateReady`. Каталог, который git отверг по другой причине, — `*RejectedError` с причиной git. Правило «вне репозитория» — прежнее из `CanInit`: ни в каталоге, ни выше нет `.git`, и git ответил `not a git repository (or any …`.

`gitx.Installed() error`: `exec.LookPath("git")`; на macOS путь `/usr/bin/git` — заглушка, пока нет инструментов разработчика: проверяется `usr/bin/git` в каталоге `DEVELOPER_DIR`, `/var/db/xcode_select_link` и двух каталогах по умолчанию, а если нигде нет — код выхода `xcode-select -p`. Запускать саму заглушку нельзя: она открывает системное окно. Поэтому `gitx.Run` зовёт `Installed` первым и возвращает `ErrNotInstalled`.

## 2. Папка вне git

- `files.List`, `files.Grep` и подсказка `@` в состояниях `StateMissing` и `StateOutside` не зовут git: обход диска на Go, не больше 50 000 файлов, без `.git` и `.fibe`. Скрываются каталоги зависимостей и кэшей (`gitx.NoiseDirs`: `node_modules`, `.venv`, `venv`, `__pycache__`, `.tox`, `.mypy_cache`, `.pytest_cache`, `.gradle`, `.next`; `build`, `dist`, `target` и `vendor` не берутся: там бывают свои исходники) — в дереве как игнорируемые, под тем же переключателем. `.gitignore` папки дерево и поиск не читают: вне репозитория git правил не отдаёт. Первый коммит и снимки его учитывают.
- Снимок вне репозитория: к правилам теневого репозитория добавляются `NoiseDirs` и файлы секретов. Файл, записанный инструментом правки, входит в снимок всегда, как и раньше.

## 3. Доверие

`CheckRepoTrust`: при `StateOutside` и `StateMissing` и заданных `RepoExec` — отказ с полями и способом исправить.

## 4. Рой

- `SwarmState.Needs`: `""`, `"git"`, `"repository"`, `"commit"`. `swarmUnavailable` определяет его до набора инструментов; причина — текст для пользователя.
- `Service.SwarmReady(ctx, repo) SwarmReady` — причина и `Needs` для кнопки. Окно спрашивает его при открытии вкладки, в конце хода, после создания репозитория и по «Check again»: состояние git меняют и вне приложения.
- `Service.SwarmBase(ctx, repo) (gitx.FirstCommit, error)` — что войдёт в первый коммит: список берёт `git ls-files` временного репозитория над папкой, поэтому `.gitignore` действует; `Files`, `Left` (путь и причина: `secret`, `dependencies`, `large`, `repository`), `State` — есть ли уже репозиторий.
- `Service.CreateSwarmBase(ctx, repo, files)` — под замком рабочей копии: состояние перепроверяется, `git init` при `StateOutside`, `git add` показанных файлов, коммит. Файл, появившийся после показа, не входит; пропавший — пропускается. В репозитории без коммитов уже проиндексированное пользователем входит и показано.
- Автор, подпись, хуки — как в D-109.
- Кнопка «Hand to swarm» при `Needs` `repository` и `commit` включена и открывает окно; после создания задача остаётся в поле, и рой предлагается той же кнопкой. При `git` — выключена с причиной.
- Оркестратор при `Needs` получает причину вместо инструмента роя и говорит о ней пользователю.

## 5. Окно

- `GitNotice` над полем ввода при `StateMissing`: текст, «Install git» (macOS: `xcode-select --install`), команда для Linux, «Check again».
- `ProjectBar` вопроса больше не задаёт; `CanCreateRepository` и `CreateRepository` убираются.
