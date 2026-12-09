# Tasks

## 1. Код (рой)

- [ ] 1.1 `config`: `RepoDir`, `RepoExec` (design §1)
- [ ] 1.2 `gitx.Repo.TracksFibeConfig` (design §2)
- [ ] 1.3 `run.CheckSandbox` и `checkRepoTrust`; вызовы в `RunTask`, `DoTask`, `Doctor`, `SelectTask` и `bench.Run` (design §3)
- [ ] 1.4 `ExecRequest.IgnoreRepoSettings` и источники настроек `claude`; планировщик и судья `fibe select` (design §4)
- [ ] 1.5 Замороженные тесты зелёные: `internal/core/config/repo_exec_test.go`, `internal/core/gitx/tracks_config_test.go`, `internal/core/run/repo_trust_test.go`, `internal/core/bench/repo_trust_bench_test.go`, `internal/core/executor/setting_sources_test.go`

## 2. Документы

- [ ] 2.1 README, `DECISIONS.md`, архив change'а (оркестратор, после слияния)
