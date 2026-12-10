# Design: exact-candidate-tree

## §1 Снимок

`Repo.snapshotTree(ctx, dstDir, ref) error` готовит репозиторий без коммитов. Вызывают `createIsolatedSnapshot` и `TaskSnapshot`, коммит `base` делают они сами. Шаги (`r.Root` — репозиторий пользователя, `dst` — `filepath.Abs(dstDir)`):

1. в `r.Root`: `rev-parse --verify <ref>^{tree}` — дерево; `rev-parse --show-object-format` — формат объектов;
2. `MkdirAll(dst)`, в `dst`: `init -q --object-format=<формат>`;
3. в `r.Root`: `config --get core.autocrlf`; задана — в `dst`: `config core.autocrlf <значение>`; код выхода 1 — не задана, любой другой отказ — ошибка;
4. в `r.Root`: `pack-objects --revs --stdout -q`, на входе строка с деревом; вывод — на вход `index-pack --stdin` в `dst`. На входе дерево, а не коммит: иначе в снимок попала бы история;
5. в `dst`: `read-tree <дерево>`;
6. в `r.Root`: `checkout-index -a -f` (`-f` — для имён, различающихся только регистром) с `GIT_INDEX_FILE=<dst>/.git/index` и `GIT_WORK_TREE=<dst>` в окружении — файлы раскладываются по индексу снимка, а фильтры и их служебный каталог — пользователя;
7. файлы, которые изменёнными считает снимок, но не репозиторий пользователя, добавляются в индекс снимка: их фильтр или атрибут снимок не знает, и иначе они стали бы правкой каждого кандидата. Оба списка даёт `-c diff.autoRefreshIndex=true diff --no-ext-diff --no-textconv --ignore-submodules=all --name-only -z --`: первый — в `r.Root` с `-c core.splitIndex=false` (иначе git положил бы общую часть индекса снимка в `.git` пользователя) и окружением шага 6, но `GIT_INDEX_FILE` — копия индекса снимка `<dst>/.git/index.user`; второй — в `dst`, с индексом снимка. Копия удаляется при любом исходе. Разность непуста — `--literal-pathspecs add -u --pathspec-from-file=- --pathspec-file-nul`.

Один индекс на оба `diff` нельзя: первый записал бы в него время файла, а второй и `add -u` поверили бы этому времени и содержимое не прочитали. Файл с фильтром из `.git/config` попадал бы в базу, только если раскладка уложилась в одну секунду.

Просто `add -u` нельзя: файл, закоммиченный с CRLF до появления `text`, он записал бы в базу снимка с LF, и патч победителя не лёг бы на ветку. Такой файл изменённым считает и репозиторий пользователя, поэтому он остаётся как в базе.

`TaskSnapshot` после `snapshotTree` пишет файлы `overlayPaths`, как сейчас, и добавляет их через `addPaths` (§3); список пуст — `addPaths` не вызывается.

`extractTar` и импорты `archive/tar`, `io` удаляются.

### Файл под фильтром

Служебный каталог у снимка свой, поэтому файл под фильтром он верно записать не может. Фильтра из `.git/config` снимок не знает, и в патч попал бы открытый текст: у git-crypt — секрет. Общий фильтр он запустит, но без ключа из `.git` пользователя фильтр молча пропустит текст как есть, а git-lfs положит содержимое в каталог, который удаляется вместе со снимком: в ветке останется указатель. Поэтому `Workspace.Diff` изолированного снимка после `write-tree` и до снятия патча зовёт `Workspace.checkFilters(ctx, tree, tmpDir) error` (`tmpDir` — временный каталог самого `Diff`):

1. действующие фильтры пользователя: в `r.Root` `config -z --name-only --get-regexp '^filter\..*\.(clean|process)$'`, один вызов на весь дифф. Код выхода 1 при живом контексте — фильтров нет, проверка закончена. Имя — ключ без `filter.` в начале и без части после последней точки: в самом имени точки бывают;
2. пути: в снимке `diff --name-only -z --no-renames --diff-filter=d --ignore-submodules=all <baseSHA> <tree> --`; пусто — проверка закончена;
3. индекс `<tmpDir>/attrs` строится в снимке: `-c core.splitIndex=false read-tree <tree>` с `GIT_INDEX_FILE`. С разделённым индексом общая часть легла бы в служебный каталог снимка, и репозиторий пользователя её не нашёл бы;
4. имена фильтров: в `r.Root` `check-attr --cached -z --stdin filter` по этим путям с окружением `GIT_INDEX_FILE` (индекс шага 3), `GIT_OBJECT_DIRECTORY=<служебный каталог снимка>/objects` (иначе git не прочитает `.gitattributes` кандидата) и `GIT_WORK_TREE=<каталог снимка>` (иначе при запуске из подкаталога пути считались бы от него). Все три пути абсолютные. Ответ — тройки «путь, `filter`, имя»;
5. имя есть среди действующих фильтров — `ErrDiffFailed` с путём и именем фильтра.

Отказ самих команд — `diffCmdError`, как у остальных команд `Diff`. Рой превращает `ErrDiffFailed` в `DQ_DIFF_FAILED` этого кандидата и идёт дальше.

Связанной копии проверка не нужна: её `add -A` идёт с настройками и служебным каталогом пользователя.

## §2 Ветка результата

`CreateResultBranch`, в той же временной рабочей копии базового коммита:

1. замороженная база отличается от базового коммита — `read-tree <frozenSHA>`. Дифф между ними больше не нужен;
2. `WinnerPatch` не пуст — `apply --cached --whitespace=nowarn`;
3. `commit`, как сейчас, без `add -A`;
4. каждый зонд: `hash-object -w --stdin --path=<путь через />` (с `--path` текст проходит фильтр пользователя, как при `git add`), затем `update-index --add --cacheinfo 100644,<sha>,<путь через />`; потом `commit`, как сейчас.

Файлы рабочей копии при этом отстают от индекса. Это не мешает: `commit` берёт индекс, а копия удаляется.

## §3 Названные файлы

`Repo.addPaths(ctx, dir, paths []string) (proc.Result, error)` — `--literal-pathspecs add -f -- <пути>`. Вместо `add -A` его зовут `PrepareFrozenBase` (пути после `filepath.Clean` и приведения к корню), `CommitFiles` и `TaskSnapshot`. Перед добавлением каждый путь раскрывается через `filepath.EvalSymlinks`: запись прошла сквозь ссылку, и изменился файл, на который она ведёт; путь за пределами `dir` — ошибка. После добавления — `--literal-pathspecs ls-files --error-unmatch -- <пути>`: о пути, который git знает в другом регистре, `add` молчит.

Буквальные имена — потому что `:x.txt` или `[a].txt` git иначе читает как шаблон.

`PrepareFrozenBase` решает, есть ли что коммитить, по `diff --no-ext-diff --no-textconv --cached --name-only HEAD --`, а не по `status`: файл, который git считает изменённым из-за атрибутов, в индекс не попал, и коммит был бы пустым.

## §4 Дожим

`Workspace.ApplyPatch(ctx, patch string) error` — `apply --whitespace=nowarn`, затем `apply --cached --whitespace=nowarn`, обе в каталоге копии с патчем на входе. `runOne` зовёт его вместо своего `gitx.Run`; текст ошибки `apply seed patch for …` прежний. Не `apply --index`: он отказывает, если файл на диске отличается от индекса из-за атрибутов.

## §5 Флаги `diff`

- `Workspace.Diff`, `--binary`: `--submodule=short --ignore-submodules=none`;
- `Workspace.Diff`, `--numstat`, и `ChangesSince`: `--ignore-submodules=none`.

Флаги, а не настройки в `ownConfig`: `ignore` из `.gitmodules` сильнее `diff.ignoreSubmodules`.
