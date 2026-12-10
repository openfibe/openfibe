# Design: сломанная копия одного кандидата не обрывает весь рой

## §1 `gitx`

`ErrDiffFailed = errors.New("cannot take diff of working copy")`.

`Workspace.stageAll(ctx) error` заменяет `w.git(ctx, "add", "-A")` в `Diff` и `ChangesSince`:

1. `git add -A`; успех — выход.
2. Контекст отменён или ошибка — `ErrWorkspaceLost`: вернуть её без восстановления.
3. `os.RemoveAll(<gitDir>/index.lock)`, снова `add -A`; успех — выход.
4. `git read-tree <baseSHA>` — пишет индекс заново, старый не читая; снова `add -A`.
5. Отказ — последняя ошибка. Она важнее первой: `index.lock` мог заслонить настоящую причину.

Шаги 3–4 перед каждой следующей командой действуют при тех же условиях, что шаг 2. `RemoveAll` ссылку не раскрывает, а `w.check` уже проверил, что `gitDir` — каталог, не ссылка: за пределы служебного каталога копии удаление не выходит. Перед `read-tree` проверка повторяется сама, внутри `w.git`.

Индекс строится из коммита, а не пустой: иначе `add -A` пропустил бы отслеживаемый файл, который подходит под `.gitignore`, и патч удалил бы его.

`read-tree` строит индекс от `baseSHA`, а не от `HEAD` копии: дифф снимается от `baseSHA`, а `HEAD` кандидат мог увести куда угодно. Настройки sparse-checkout на результат не влияют — проверено.

Ошибки `add -A`, `write-tree` и обеих команд `diff` собирает один помощник: контекст отменён или копия потеряна — текст как сейчас, без `ErrDiffFailed`; иначе `%w` от `ErrDiffFailed`, действие, ошибка и stderr git. Обе цепочки (`ErrDiffFailed` и исходная ошибка) остаются видны `errors.Is`.

`ChangesSince` возвращает ту же ошибку `stageAll`; вызывающие её не различают.

Проверка коммита снимка (`cat-file -e`): к `ErrWorkspaceLost` и каталогу добавляется ошибка git и его stderr; если ошибка уже `ErrWorkspaceLost` (git не запускался), она возвращается как есть.

## §2 `gate`

`DQDiffFailed DQReason = "DQ_DIFF_FAILED"`.

`VerifyManifest` до чтения делает `os.Stat`:

- `os.ErrNotExist`, `syscall.ENOTDIR`, `syscall.ELOOP` — изменён;
- не обычный файл (`!Mode().IsRegular()`) — изменён;
- прочая ошибка — ошибка сверки, как сейчас.

`Stat`, а не `Lstat`: ссылка на файл с тем же содержимым допускается, как раньше.

## §3 `swarm`

В `runOne` рядом с `ErrWorkspaceLost`: `errors.Is(err, gitx.ErrDiffFailed)` → `cand.DQ = gate.DQDiffFailed`, `cand.GateOutput = err.Error()`, возврат без ошибки. Действует и для `repair`, `escalate`, платного кандидата.

## Проверенные факты (git 2.54)

| Состояние копии | `git add -A` | После восстановления |
|---|---|---|
| `index.lock` | 128 | 0 |
| мусор в `index` | 128 | 0 |
| `git init` в подкаталоге, без коммитов | 128 | 128 |
| файл с правами 000 | 128 | 128 |
| FIFO, каталог с правами 000 | 0 | — |
