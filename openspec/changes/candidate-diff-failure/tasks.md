# Tasks

## 1. Отказ снятия диффа

- [x] 1.1 `gitx`: `ErrDiffFailed`, `Workspace.stageAll`, общий помощник ошибок, текст git у потерянного снимка (design §1)
- [x] 1.2 `gate`: `DQDiffFailed`; `VerifyManifest` считает не обычный файл изменённым (design §2)
- [x] 1.3 `swarm`: `DQ_DIFF_FAILED` в `runOne` (design §3)
- [x] 1.4 Замороженные тесты зелёные: `internal/core/gitx/diff_failure_test.go`, `internal/core/gate/frozen_path_kind_test.go`, `internal/core/swarm/diff_failure_test.go`

## 1a. Правки по ревью `b39f611`

- [ ] 1.5 `gitx`: перед `read-tree` убирается `index`, отказ `read-tree` — последняя ошибка; пробная запись объекта до `ErrDiffFailed` (design §1)
- [ ] 1.6 `gate`: `os.ErrPermission` и `syscall.ENAMETOOLONG` у `Stat` — файл изменён (design §2)
- [ ] 1.7 Замороженные тесты зелёные: `internal/core/gitx/diff_failure_fix1_test.go`, `internal/core/gate/frozen_path_access_test.go`, `internal/core/swarm/diff_failure_fix1_test.go`

## 2. Документы

- [ ] 2.1 README, `DECISIONS.md`, архив change'а (оркестратор, после слияния)
