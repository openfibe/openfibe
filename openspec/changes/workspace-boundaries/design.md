# Design: workspace-boundaries

## §1. `gitx`: служебный каталог рабочей копии

`Workspace` получает неэкспортируемое поле `gitDir` — абсолютный путь служебного каталога git. `CreateWorkspace` заполняет его сразу после создания копии, до возврата вызывающему: вывод `git rev-parse --absolute-git-dir` в каталоге копии (для связанной копии — `<репозиторий>/.git/worktrees/<имя>`, для снимка — `<копия>/.git`). Ошибка этой команды — ошибка `CreateWorkspace`, созданный каталог убирается (`Cleanup`).

Новый метод `func (w *Workspace) git(ctx context.Context, args ...string) (proc.Result, error)`:

1. проверяет, что `w.Path` — каталог и что `<gitDir>/HEAD` существует (`os.Lstat`); нет — `fmt.Errorf("%w: %s", ErrWorkspaceLost, <отсутствующий путь>)`, git не запускается;
2. запускает git в `w.Path` с окружением процесса, поверх которого стоят `GIT_DIR=<gitDir>` и `GIT_WORK_TREE=<абсолютный путь копии>`.

Через него идут все команды git в `Diff`, `ChangesSince` и `ReadStaged`. `CreateWorkspace`, `PrepareFrozenBase`, `CommitFiles`, `CreateResultBranch` работают с копиями, в которых код кандидата ещё не исполнялся, и не меняются.

`var ErrWorkspaceLost = errors.New("working copy is lost")`. Обёртки вызывающих (`git add in working copy: %w (…)`) сохраняются: `errors.Is` видит ошибку через них.

## §2. `sandbox.HostEnv`

`func HostEnv(dir string) []string` — переменные, которые добавляются к окружению программы, запускаемой в рабочей копии `dir` на машине:

- `PWD=<dir>` — `exec` подставляет его сам только при окружении по умолчанию;
- `GIT_CEILING_DIRECTORIES=<каталог над dir>`; непустое значение из окружения процесса сохраняется перед ним через `os.PathListSeparator`. Каталог — `filepath.Dir` от абсолютного пути `dir`;
- `GOWORK=off`, если в `dir` нет записи `go.work` (`os.Lstat`), а в одном из каталогов выше она есть. Каталоги выше перебираются по абсолютному пути `dir` и по его раскрытому от ссылок варианту.

Ошибка `filepath.Abs` — берётся `dir` как есть; ошибка раскрытия ссылок — второй перебор пропускается.

`Host.Run` запускает `proc.Run` с окружением `append(os.Environ(), HostEnv(dir)...)`. Через `Host` идут гейт, предполётная проверка и ячейки зондов. При повторе имени действует последнее значение: так список сворачивает `os/exec`. Ссылки в `GIT_CEILING_DIRECTORIES` git раскрывает сам (проверено на git машины), пустого элемента в списке быть не должно — он это отключает.

`Host` получает поле `InPlace bool` — команда идёт в самом репозитории пользователя, а не в рабочей копии; тогда `Run` вызывает `proc.Run` с окружением `nil`, как сейчас. Его ставит только `Doctor`: без песочницы гейт запускается через `sandbox.Host{InPlace: true}`. Гейт `doctor` с песочницей идёт в контейнере, его это не касается.

`CLIExecutor` добавляет `HostEnv(req.WorkDir)` к окружению `claude` в обеих полосах. Встроенный `terminal` в ветке запуска на машине добавляет `HostEnv(s.root)` **до** своих `GOPROXY`…`GOWORK`: его `GOWORK` остаётся последним.

Перебор каталогов выше — экспортируемая `func GoWorkAbove(dir string) bool`, ею пользуются `HostEnv` и `goWork` в `native/tools`. `goWork(root)` возвращает `off`, если `go.work` в корне есть и это не обычный файл либо его нет и `sandbox.GoWorkAbove(root)`; иначе — пустую строку (переменная задаётся всегда и перекрывает окружение `fibe`).

## §3. Дисквалификация

`gate.DQWorkspaceLost DQReason = "DQ_WORKSPACE_LOST"`. В `runOne` ошибка `ws.Diff`, для которой `errors.Is(err, gitx.ErrWorkspaceLost)`, даёт кандидата с этим `DQ` и текстом ошибки в `GateOutput`, без ошибки: остальные поля (ход работы, токены, транскрипт) сохраняются, гейт не запускается. Отмена контекста остаётся ошибкой.

## §4. Проверки

Тесты работают настоящим `git` и `go` на `t.TempDir()`, сеть не нужна. Каждый тест `gitx` сверяет и индекс репозитория пользователя (`git status --porcelain` до и после).
