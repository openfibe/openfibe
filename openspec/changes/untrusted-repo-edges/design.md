# Design: untrusted-repo-edges

## §1. `.fibe` из коммита

`Repo.CheckFibeDir(ctx) error` в `gitx`:

1. `.fibe` нет на диске каталога запуска (`os.Lstat`, `ErrNotExist`) — `nil`: писать не через что.
   Затем `git rev-parse --is-inside-work-tree`: ответ `false` (каталог рядом с голым репозиторием) — тоже `nil`: файлов из коммита в нём нет, а `--show-toplevel` там падает.
2. `git rev-parse --show-toplevel` и отдельно `--show-prefix` (у вывода убирается один `\n`), затем `git ls-files -z --stage --full-name -- :/`. Весь индекс, а не `-- .fibe`: имя в индексе может быть в другом регистре.
3. Интересны записи `120000` (ссылка) и `160000` (подмодуль), у которых первые `глубина prefix + 1` частей пути — каталог `.fibe` каталога запуска: на диске это тот же файл (`os.SameFile` с `Lstat` из п. 1), в каком бы регистре он ни был записан.
4. На диске записи уже нет — пропуск. Ссылка на диске — ссылка: `repository tracks symbolic link %s: fibe would write through it, remove the link first`. Подмодуль наполнен, если в нём на диске есть `.git`: сам по себе непустой каталог не признак, его наполняет и `fibe`. Ошибка: `repository tracks submodule %s: fibe would write into it, remove the submodule first`.

Вызов — первым действием под мьютексом в `excludeFibeDir`: через него проходят все операции, которые заводят копию под `.fibe/wt`, до `RemoveAll`. `fibe run` и `fibe plan` создают копию раньше, чем пишут в `.fibe/runs`. `fibe select` пишет отчёт и логи в `.fibe/runs` и без копии, поэтому зовёт `CheckFibeDir` сам, сразу после проверки статуса отчёта и до первой записи: `fibe select %s: %w`; `gitx.NewRepo` для этого поднимается выше. Чтение отчёта по ссылке ничего не меняет, а сообщение о статусе остаётся первым.

## §2. Путь в `.git`

`addPaths` уже раскрывает ссылки и отвергает путь вне каталога. Добавляется: часть раскрытого относительного пути равна `.git` без учёта регистра — `path %s leads into the .git directory`. Это первая команда git после записи файлов, поэтому подменённый адрес не используется.

## §3. Четвёртый взгляд на фильтры

В `views` функции `checkFilters` добавляется последним `{w.baseSHA, snapRun, "git filter check in isolated snapshot"}`. Настройки фильтров по-прежнему читаются один раз на пару «репозиторий, снимок», число запусков git от числа файлов не зависит.

## §4. Эскалация после отказа из-за фильтра

- `gitx.FilteredFileError{Path, Filter}`; `checkFilters` возвращает `fmt.Errorf("%w: %w", ErrDiffFailed, &FilteredFileError{…})`. Текст ошибки прежний.
- `swarm.CandidateResult.FilterRefused` (`json:"filter_refused,omitempty"`) ставится через `errors.As` там, где ставится `DQDiffFailed`.
- `run.allFilterRefused(local, repair)`: локальные есть, у всех `FilterRefused`, и у дожима, если он дал кандидата, тоже. Тогда вместо `escalate(1)` — `RunReport.EscalationSkipped` (`json:"escalation_skipped,omitempty"`) с текстом `every candidate changed a file under a git filter, which an isolated snapshot does not support`. Проверка стоит внутри условия «эскалация положена» и действует, только пока бюджет позволяет платный вызов: при исчерпанном бюджете эскалации нет и так, поле остаётся пустым.
- `cmd/fibe/main.go`, сводка: `  escalate(1): skipped: %s`.
