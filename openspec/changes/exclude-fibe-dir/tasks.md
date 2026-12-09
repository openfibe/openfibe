# Tasks

## 1. Исключение `.fibe/` в `gitx`

- [x] 1.1 Метод `excludeFibeDir` в `internal/core/gitx/gitx.go`: путь через `git rev-parse --git-path info/exclude`, проверка строк, дозапись одним `Write`, отдельный мьютекс (design §1–§4)
- [x] 1.2 Вызов перед подготовкой каталога рабочей копии в `CreateWorkspace`, `PrepareFrozenBase`, `CommitFiles`, `CreateResultBranch`; при ошибке каталог под `.fibe/wt/` не создаётся (design §1, §5)
- [x] 1.3 Замороженные тесты зелёные: `internal/core/gitx/exclude_fibe_test.go`, `internal/core/run/exclude_fibe_test.go`

## 2. Правки по ревью `10d6eea`

- [x] 2.1 Путь `info/exclude`: относительный вывод git приводится к абсолютному через `filepath.EvalSymlinks(r.Root)` (design §2)
- [x] 2.2 Сравнение строк по правилам git: один завершающий `\r`, затем пробелы в конце; начало строки не обрезается (design §3)
- [x] 2.3 Комментарий метода `excludeFibeDir` без слова «неразвитыми»

## 3. Документы

- [ ] 3.1 README (шаг `.gitignore` в быстром старте, раздел «Security model»), `DECISIONS.md` D-040
