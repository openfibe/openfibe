# Design: diff-git-edges

## §1 Команды `diff`

- `ownConfig` получает `attr.tree=` (пустое значение — «не задано»). `Workspace.Diff` передаёт своё `-c attr.tree=<база>` в аргументах: они идут после `ownConfig` и действуют.
- `Workspace.gitEnv(ctx, extra []string, args ...string)` — прежнее тело `Workspace.git`, к окружению которого после `GIT_DIR` и `GIT_WORK_TREE` дописывается `extra`. `Workspace.git` вызывает его с `nil`.
- `Workspace.Diff`: обе команды `diff` идут через `gitEnv` с `GIT_INDEX_FILE=<временный каталог>/index`: каталог создаёт `os.MkdirTemp` и убирает сам `Diff`, файла в нём нет, git считает индекс пустым. Не служебный каталог копии: у снимка он внутри копии, и кандидат мог бы положить туда свой индекс.
- Последний аргумент трёх команд `diff` (`--binary`, `--numstat`, `--name-status` в `ChangesSince`) — `--`.

Почему индекс мешает: сравнивая деревья, `git diff` его не загружает, но для вывода ссылки на вложенный репозиторий загружает, и дальше для каждого файла решает, не взять ли готовый с диска.

## §2 Индекс копии

`Workspace.stageAll`:

1. `os.Lstat(<gitDir>/index)` прошёл и это не обычный файл — сразу шаг 3. Любая ошибка `Lstat` — обычный путь: потерю копии распознает `w.git`.
2. Как сейчас: `add -A`, `index.lock`, `add -A`.
3. `Workspace.rebuildIndex`: `w.check()` — после шага 1 ни одна команда git ещё не выполнялась, и служебный каталог, подменённый ссылкой, увёл бы удаление за пределы копии; `os.RemoveAll` для `index.lock`, затем для `index`; `read-tree <baseSHA>`; `add -A`. Отказ любого шага — последняя ошибка, следующий не запускается. Отказ удаления оформляет `diffCmdError` с действием `remove index of working copy`.

Жёсткая ссылка на чужой файл не мешает: git пишет новый файл и переименовывает его.

## §3 Сбой машины

`canWriteObject` заменяет `Workspace.userObjectsError(ctx, stderr) error` — `nil`, если репозиторий пользователя исправен:

1. путь базы — `git rev-parse --path-format=absolute --git-path objects` в `w.repo.Root`; отказ — ошибка;
2. путь есть в `stderr` отказавшей команды — ошибка `git refused to write to <путь>`;
3. пробная запись, как сейчас; отказ — ошибка `write trial object: …` с ответом git.

`diffCmdError`: отказ не лечимый — прежний текст; `userObjectsError` вернула ошибку — прежний текст, к которому добавлено `; repository cannot store git objects: <она>`, без `ErrDiffFailed`; иначе `ErrDiffFailed`.

База снимка лежит внутри копии, под `.fibe/wt/`, и её путь с путём базы пользователя не совпадает: снимок, который кандидат закрыл сам, остаётся его виной.
