# Tasks

## 1. Код (рой)

- [x] 1.1 `config`: `RepoDir`, `RepoExec` (design §1)
- [x] 1.2 `gitx.Repo.TracksFibeConfig` (design §2)
- [x] 1.3 `run.CheckSandbox` и `checkRepoTrust`; вызовы в `RunTask`, `DoTask`, `Doctor`, `SelectTask` и `bench.Run` (design §3)
- [x] 1.4 `ExecRequest.IgnoreRepoSettings` и источники настроек `claude`; планировщик и судья `fibe select` (design §4)
- [x] 1.5 Замороженные тесты зелёные: `internal/core/config/repo_exec_test.go`, `internal/core/gitx/tracks_config_test.go`, `internal/core/run/repo_trust_test.go`, `internal/core/bench/repo_trust_bench_test.go`, `internal/core/executor/setting_sources_test.go`
- [x] 1.6 Круг правок по ревью `8496e4f`: `TracksFibeConfig` сверяет файлы на диске, а не только имена (design §2)
- [x] 1.7 Круг правок по ревью `8496e4f`: `--setting-sources user` локальной полосе в песочнице (design §4)
- [x] 1.8 Круг правок по ревью `cf50ce0`: `TracksFibeConfig` смотрит весь индекс, запуск из подкаталога (design §2)
- [x] 1.9 Круг правок по ревью `cf50ce0`: `--setting-sources` локальной полосы в песочнице — пустой, а не `user` (design §4)

## 2. Документы

- [x] 2.1 README, `DECISIONS.md`, архив change'а (оркестратор, после слияния)
