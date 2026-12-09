# Tasks

## 1. Границы рабочей копии

- [x] 1.1 `gitx`: поле `gitDir`, метод `Workspace.git`, `ErrWorkspaceLost`; `Diff`, `ChangesSince`, `ReadStaged` идут через него (design §1)
- [x] 1.2 `sandbox.HostEnv`, `Host.Run` и `Host.InPlace`; `Doctor` без песочницы запускает гейт с `InPlace` (design §2)
- [x] 1.3 Окружение `CLIExecutor` и `terminal` встроенного исполнителя; `goWork` (design §2)
- [x] 1.4 `gate.DQWorkspaceLost` и дисквалификация в `runOne` (design §3)
- [x] 1.5 Замороженные тесты зелёные: `internal/core/gitx/workspace_boundaries_test.go`, `internal/core/sandbox/host_env_test.go`, `internal/core/gate/host_env_gate_test.go`, `internal/core/executor/host_env_cli_test.go`, `internal/core/native/tools/host_env_terminal_test.go`, `internal/core/swarm/workspace_lost_test.go`, `internal/core/run/doctor_in_place_test.go`

## 1а. Круг правок по ревью `cf828fe`

- [x] 1.6 `Workspace.baseSHA`, `check`, повторная проверка после отказа git; `Diff` от `baseSHA`, проверка коммита снимка (design §1, «Круг правок»)
- [x] 1.7 Замороженные тесты зелёные: `internal/core/gitx/workspace_boundaries_fix1_test.go`, `internal/core/swarm/workspace_lost_fix1_test.go`

## 2. Документы

- [x] 2.1 README, `DECISIONS.md`, архив change'а (оркестратор, после слияния)
