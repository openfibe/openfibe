# Tasks: no-writes-outside

## 1. Код

- [ ] 1.1 `writeInside` и её вызовы в `PrepareFrozenBase`, `CommitFiles`, `TaskSnapshot` (design §1)
- [ ] 1.2 `saveProbeFiles` не пишет, если старый каталог не удалён (design §2)
- [ ] 1.3 `GIT_REFERENCE_BACKEND` в `repoGitEnv` (design §3)
- [ ] 1.4 Замороженные тесты зелёные: `internal/core/gitx/no_writes_outside_test.go`, `internal/core/run/no_writes_outside_test.go`, `cmd/fibe/no_writes_outside_test.go`

## 2. Документы

- [ ] 2.1 `DECISIONS.md`, архив change'а (оркестратор, после слияния)
