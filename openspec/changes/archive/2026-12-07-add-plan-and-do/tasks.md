# Tasks

Реализуется после слияния и архива `add-journal-store`: опирается на `store`, `run.Journal`, `journalEntry`.

Замороженные тесты (пишутся до запуска роя, кандидаты их не меняют):
- `internal/core/planner/planner_test.go` — `Validate`, `GateCommand`, `Parse`, `BuildPrompt`, `JSONSchema`;
- `internal/core/run/plan_test.go` — `PlanTask`, `DoTask`: попытки, бюджет, отказы, прерывание, файлы плана, отчёт, журнал, `fibe select` после `fibe do`;
- `cmd/fibe/plan_cmd_test.go` — ошибки использования `fibe plan`/`fibe do`, невалидный `--plan`, справка.

## 1. Пакет `internal/core/planner`

- [x] 1.1 `Plan`, `Saved`, `WorkflowBestOfN`, `DesignWorkflows`, `JSONSchema`, `Validate`, `GateCommand`, `Parse` (design §1). Проверка: `planner_test.go`.
- [x] 1.2 `PromptInput`, `BuildPrompt`: только ячейки `Reliable`, строка «Истории с достаточными данными нет.», ошибки предыдущей попытки (design §1). Проверка: `planner_test.go`.

## 2. `run`

- [x] 2.1 `RunSpec.EntryMode`/`PlanPaidCalls`/`Plan`, `RunReport.EntryMode`/`PlanPaidCalls`, `plan.json` в каталоге прогона, `StagePlan`, `journalEntry` с `entry_mode` и суммой `paid_calls` (design §2).
- [x] 2.2 `PlanSpec`, `ErrPlanFailed`, `buildPlan`, `PlanTask` с записью `.fibe/plans/<id>.json` (design §3).
- [x] 2.3 `DoSpec`, `DoTask`, `doCeiling` (design §4).
- Проверка: `internal/core/run/plan_test.go`.

## 3. `cmd/fibe`

- [x] 3.1 `cmdPlan`, `cmdDo`, `planSummary`, ветки `plan`/`do` в `main`, строки справки, история из журнала с предупреждением (design §5). Проверка: `cmd/fibe/plan_cmd_test.go`.

## 4. Документы и итоговая проверка

- [x] 4.1 `DECISIONS.md`: D-022; дизайн §5.5 — абзац про MVP-словарь (design §7). Отметить пункты этого файла. Проверить `go build ./... && go vet ./... && go test -count=1 ./...` и `gofmt -l` (пусто).

## Workflow follow-up

- Приёмка, ревью двумя моделями, слияние, пересборка `./fibe`.
- Живая проверка бинарником на пробном репозитории: `fibe plan "…"` (один платный вызов) и `fibe do --plan` (без платного плана).
- `openspec archive add-plan-and-do --yes`; HANDOFF.
