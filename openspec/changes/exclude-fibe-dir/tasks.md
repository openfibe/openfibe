# Tasks

## 1. Исключение `.fibe/` в `gitx`

- [x] 1.1 Метод `excludeFibeDir` в `internal/core/gitx/gitx.go`: путь через `git rev-parse --git-path info/exclude`, проверка строк, дозапись одним `Write`, отдельный мьютекс (design §1–§4)
- [x] 1.2 Вызов перед подготовкой каталога рабочей копии в `CreateWorkspace`, `PrepareFrozenBase`, `CommitFiles`, `CreateResultBranch`; при ошибке каталог под `.fibe/wt/` не создаётся (design §1, §5)
- [x] 1.3 Замороженные тесты зелёные: `internal/core/gitx/exclude_fibe_test.go`, `internal/core/run/exclude_fibe_test.go`

## 2. Документы

- [ ] 2.1 README (шаг `.gitignore` в быстром старте, раздел «Security model»), `DECISIONS.md` D-040
