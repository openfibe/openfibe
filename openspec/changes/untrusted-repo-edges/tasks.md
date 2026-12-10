# Tasks: untrusted-repo-edges

## 1. Код

- [ ] 1.1 `CheckFibeDir`, вызовы в `excludeFibeDir` и `selectTask` (design §1)
- [ ] 1.2 Отказ `addPaths` для пути в `.git` (design §2)
- [ ] 1.3 Четвёртый взгляд в `checkFilters` (design §3)
- [ ] 1.4 `FilteredFileError`, `FilterRefused`, `EscalationSkipped` и строка в сводке (design §4)
- [ ] 1.5 Замороженные тесты зелёные: `internal/core/gitx/untrusted_repo_edges_test.go`, `internal/core/run/untrusted_repo_edges_test.go`, `cmd/fibe/untrusted_repo_edges_test.go`

## 2. Тесты и документы (оркестратор)

- [ ] 2.1 Архив change'а, выпуск `v0.1.1` (после слияния)
- [x] 2.2 `busy_timeout` в `internal/core/store/store_fix1_test.go`
