# Design: diff-failure-edges

Всё — в `internal/core/gitx/gitx.go`.

## §1 Исчезнувший `index`

`Workspace.stageAll`: `os.Lstat(<gitDir>/index)` вернул `os.ErrNotExist` — сразу `rebuildIndex`, как для не обычного файла. Прочие ошибки `Lstat` — обычный путь. Служебного каталога может не быть целиком: `rebuildIndex` начинается с `w.check()` и вернёт `ErrWorkspaceLost`.

## §2 Сбой машины

`Workspace.userObjectsError(ctx, stderr)`:

1. `git rev-parse --path-format=absolute --git-common-dir` в `w.repo.Root`; отказ — ошибка, как сейчас. Путь базы — ответ без последнего перевода строки и `/objects`. `--git-path objects` раскрывает ссылку, а git в своих ошибках — нет.
2. Пробная запись, как сейчас; отказ — ошибка `write trial object: …`.
3. Поиск по строкам `stderr`: строка содержит путь базы и не содержит `<путь>/pack/` — ошибка `git refused to write to <путь>`. Строка с `<путь>/pack/tmp_` — та же ошибка.

`Workspace.diffCmdError`: после `userObjectsError` проверяется `ctx.Err()`; контекст отменён — прежний текст без причины и без `ErrDiffFailed`. Причина сбоя машины оборачивается через `%w`.
