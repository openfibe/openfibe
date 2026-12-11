# Design: candidate-guardrails

## 1. Правило о замороженных тестах

`internal/core/swarm/swarm.go`:

```go
// frozenTestsRule — правило для кандидата (текст для модели): тесты базового коммита заморожены.
const frozenTestsRule = "Frozen tests: the *_test.go files and the testdata files of the base commit must not be changed or deleted, a candidate that does it is disqualified. This rule takes precedence over the task text: if the task asks to add or change tests, write them in a new *_test.go file."
```

`runOne` передаёт `SystemAppend: LensInstruction(lens) + "\n\n" + frozenTestsRule`. Через `runOne` идут кандидаты роя, дожим и эскалация. `LensInstruction` и `Prompt` не меняются.

`internal/core/planner/planner.go`, `BuildPrompt` — раздел после «Gate rules» и перед «Journal history»:

```text
Task text rules:
- the *_test.go files and testdata already in the repository are frozen: a candidate that changes them is disqualified, so never ask to edit or extend them;
- if the task needs tests, ask for a new *_test.go file and give it a name that does not exist yet.
```

Раздел есть в каждом промпте, без условий.

## 2. `rm` в `terminal`

**Учёт.** У `Set` появляется неэкспортируемое поле — множество созданных файлов; ключ — путь от `resolve` (корень и ссылки уже разрешены). `writeFile` добавляет путь, если до записи `os.Lstat` дал `fs.ErrNotExist` и запись удалась. Перезапись существующего файла «своим» его не делает. Удалённый файл из множества уходит.

**Вызов.** `rm` добавлен в `writeModeWhitelist`. Все нынешние проверки (`compositionChars`, кавычки, белый список, `checkTerminalArgs`) идут раньше и не меняются. После них при `words[0] == "rm"` программа не запускается, работает новый метод; с песочницей — тоже он, в контейнер команда не уходит.

**Правила метода:**

1. Флаги: `--recursive`, `--force` и короткий флаг из любых букв `r`, `R`, `f` (`-rf`, `-fR`, `-ff`); каталоги удаляются, если есть `r`, `R` или `--recursive`. `--` завершает флаги. Любой другой флаг и команда без путей — отказ.
2. Путь разрешает `resolve(p, true)`: вне копии, в `.git` и через ссылку — отказ с его ошибкой. Корень копии — отказ.
3. Файл удаляется, если он обычный (`os.Lstat`) и есть в множестве.
4. Каталог удаляется только с `-r`, если в нём (`filepath.WalkDir`, без перехода по ссылкам) нет ничего, кроме каталогов и обычных файлов из множества. Пустой каталог подходит. Остаток: ненаполненный подмодуль — тоже пустой каталог, `rm -r` его удалит, и это попадёт в патч (D-071, follow-up).
5. Сначала проверяются все пути команды, потом идёт удаление: отказ по одному не удаляет ничего.
6. Удаление — через `os.OpenRoot(s.root)` и `Root.Remove` по составленному списку: файлы, затем каталоги снизу вверх. `RemoveAll` не используется: в каталоге могло появиться чужое.
7. Путь, названный дважды (сам, в другом написании или вместе со своим каталогом), удаляется один раз и ошибкой не считается.
8. Секреты: `rm .env` отклоняет прежняя проверка аргументов, даже если файл свой. Каталог, где лежит свой `.env`, удаляется целиком: содержимое при этом никуда не попадает.

Отказ по правилам 1, 3, 4 и по корню: `command not allowed: %q: rm removes only files you created with write_file (and directories that hold nothing else)`. Начало то же, что у нынешнего отказа. Успех: `exit=0\nremoved <пути команды через пробел>`.

**Описание** `terminal` получает в конец: ``; `rm` deletes only files you created with write_file``.

## 3. Что проверяют тесты

| Файл | Что |
|---|---|
| `internal/core/swarm/frozen_rule_test.go` | правило у трёх кандидатов, у дожима и у эскалации, ракурс на месте, `Prompt` дословно |
| `internal/core/planner/frozen_rule_test.go` | раздел в промпте, с `gate_cmd` и без, на повторной попытке |
| `internal/core/native/tools/rm_own_test.go` | сценарии `rm` |

Живьём: два прогона бенча `expr` бинарником с ветки — доля зелёных и мусор в патчах против `expr-en-2`, `expr-en-3`.
