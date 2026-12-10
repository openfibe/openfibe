# Tasks

## 1. Код (рой)

- [x] 1.1 `gitx.Run` и `ownConfig`; через неё — все команды `git` самого `fibe` (design §1)
- [x] 1.2 `--no-ext-diff --no-textconv` у команд `diff` (design §1)
- [x] 1.3 `sandbox.GitGuardEnv` и окружение `claude` в песочнице (design §2)
- [x] 1.4 Замороженные тесты зелёные: `internal/core/gitx/own_config_test.go`, `internal/core/executor/git_guard_test.go`, `internal/core/run/own_git_test.go`
- [x] 1.5 Круг правок по ревью `05b6d7e`: хуки из настроек, `GIT_DIFF_OPTS`, `PWD`, `--binary` (design §1)
- [x] 1.6 Круг правок по ревью `05b6d7e`: `gitx.GuardEnv` у `claude` и `terminal` вместо `sandbox.GitGuardEnv` (design §2)
- [x] 1.7 Круг правок по ревью `05b6d7e`: `gitx.TextPatch` в запросах судье и критику (design §2а)
- [x] 1.8 Замороженные тесты круга зелёные: `internal/core/gitx/own_config_test.go`, `internal/core/executor/git_guard_test.go`, `internal/core/native/tools/git_guard_terminal_test.go`, `internal/core/selector/judge_binary_test.go`, `internal/core/run/critic_binary_test.go`
- [ ] 1.9 Круг правок по ревью `284a670`: `terminal` отклоняет `--ext-diff` и `--textconv` (design §2), пробелы в `GIT_CONFIG_COUNT` (design §1)
- [ ] 1.10 Замороженные тесты круга зелёные: `internal/core/native/tools/git_guard_terminal_test.go`, `internal/core/gitx/own_config_test.go`

## 2. Документы

- [ ] 2.1 README, `DECISIONS.md`, архив change'а (оркестратор, после слияния)
