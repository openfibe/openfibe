# Tasks

## 1. Git рабочей копии

- [x] 1.1 `ownConfig`: `attr.tree=`; `Workspace.gitEnv`; `GIT_INDEX_FILE` и `--` у команд `diff` (design §1)
- [x] 1.2 Замороженный тест зелёный: `internal/core/gitx/diff_edges_test.go`

## 1a. Индекс и база объектов (ревью `9930097`)

- [x] 1.3 `Workspace.stageAll`, `Workspace.rebuildIndex` (design §2)
- [x] 1.4 `Workspace.userObjectsError` вместо `canWriteObject`, текст `diffCmdError` (design §3)
- [x] 1.5 Замороженный тест зелёный: `internal/core/gitx/diff_edges_index_test.go`

## 2. Документы

- [ ] 2.1 `DECISIONS.md`, архив change'а (оркестратор, после слияния)
