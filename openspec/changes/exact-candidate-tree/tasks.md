# Tasks

## 1. Точные деревья

- [x] 1.1 `Repo.snapshotTree`, `createIsolatedSnapshot`, `TaskSnapshot`; `extractTar` удалён (design §1)
- [x] 1.2 `CreateResultBranch` собирает ветку в индексе (design §2)
- [x] 1.3 `Repo.addPaths` в `PrepareFrozenBase`, `CommitFiles`, `TaskSnapshot` (design §3)
- [x] 1.4 `Workspace.ApplyPatch` и `runOne` (design §4)
- [x] 1.5 Флаги подмодулей у команд `diff` рабочей копии (design §5)
- [x] 1.6 Замороженные тесты зелёные: `internal/core/gitx/exact_tree_test.go`, `internal/core/swarm/exact_tree_test.go`, `internal/core/gitx/diff_edges_test.go`

### Круг fix1 (ревью `c59043e`)

- [x] 1.7 `addPaths`: ссылка раскрывается, чужой регистр — ошибка (design §3)
- [x] 1.8 `snapshotTree`: шаги 6 и 7 (design §1)
- [x] 1.9 Замороженные тесты зелёные: `internal/core/gitx/exact_tree_fix1_test.go`

### Круг fix2 (ревью `7730a3f`)

- [x] 1.10 `snapshotTree`, шаг 7: у `diff` в репозитории пользователя своя копия индекса (design §1)
- [x] 1.11 Замороженные тесты зелёные: `internal/core/gitx/exact_tree_fix2_test.go`

### Круг fix3 (ревью `6faa871`)

- [x] 1.12 `Workspace.checkFilters` и её вызов в `Workspace.Diff` изолированного снимка (design §1)
- [x] 1.13 `CreateResultBranch`: зонд проходит фильтр (design §2)
- [x] 1.14 Замороженные тесты зелёные: `internal/core/gitx/exact_tree_fix3_test.go` и `exact_tree_fix2_test.go`

### Круг fix4 (ревью `85cbeae`)

- [x] 1.15 `Workspace.checkFilters` отказывает по любому действующему фильтру пользователя; `configGet` и `checkAttrNames` удалены (design §1, «Файл под фильтром»)
- [x] 1.16 Замороженные тесты зелёные: `internal/core/gitx/exact_tree_fix4_test.go` и `exact_tree_fix3_test.go`

### Круг fix5 (ревью `fa8e49d`)

- [x] 1.17 `Workspace.restoreUntouched` и `blobID`: файл, байты которого равны базе, в дифф не попадает (design §1, «Нетронутый файл»)
- [x] 1.18 `filteredPaths`; `Workspace.checkFilters`: три взгляда (design §1, «Файл под фильтром»)
- [x] 1.19 Замороженные тесты зелёные: `internal/core/gitx/exact_tree_fix5_test.go` и прежние

## 2. Документы

- [ ] 2.1 `DECISIONS.md`, архив change'а (оркестратор, после слияния)
