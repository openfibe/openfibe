# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/selector/unavailable_test.go`, `internal/core/run/progress_test.go`, `internal/core/run/resilience_test.go`, `internal/core/run/select_test.go`, `cmd/fibe/main_test.go`.

## 1. Распознавание отказа платного агента (`selector`)

- [ ] 1.1 Добавить `selector.ErrAgentUnavailable` и проверку `IsError || TimedOut` сразу после `exec.Run` в `Judge` и `RunBlindProbes` (до разбора JSON и сбора файлов зондов); проверить `go test -count=1 ./internal/core/selector` (замороженный `unavailable_test.go` и существующие тесты).

## 2. Хуки кандидатов (`swarm`)

- [ ] 2.1 Добавить в `BestOfNOptions` поля `OnCandidateStart func(index int, lens Lens)` и `OnCandidateDone func(CandidateResult)`, вызывать их в `RunBestOfN` (старт — после захвата слота, итог — после `runOne`); проверить `go test -count=1 ./internal/core/swarm`.

## 3. События, статус `JUDGE_UNAVAILABLE` и данные для повторного выбора (`run`)

- [ ] 3.1 Добавить `Event`, `EventKind`, `Stage`, `RunSpec.OnEvent` и последовательный эмиттер; эмитить `stage_start` для `preflight`/`swarm`/`probes`/`judge`/`repair`/`escalate`/`branch`, `candidate_start`/`candidate_done` (через хуки `swarm`, для repair и эскалации — из `run`) и `task_done` на каждом возврате после создания отчёта; проверить замороженным `progress_test.go`.
- [ ] 3.2 Добавить `StatusJudgeUnavailable`, поля `RunReport` `BaseSHA`, `FrozenSHA`, `MaxPaidCalls`, `JudgeUnavailable`, `ProbesUnavailable`, запись `task.md` в `RunDir`; при `ErrAgentUnavailable` от зондов — продолжать без зондов, от судьи (основного и repair) — `JUDGE_UNAVAILABLE` без ошибки и без `repair(1)`/эскалации; проверить замороженным `resilience_test.go` и существующими `run_test.go`/`escalate_test.go`.

## 4. Повторный выбор (`run.SelectTask`)

- [ ] 4.1 Добавить `SelectSpec` и `Engine.SelectTask` по `design.md` §6 (только статус `JUDGE_UNAVAILABLE`; проверки до вызова судьи, включая бюджет без повышения и `Cross-Family`; подгрузка только тех патчей, на которые ссылается `report.json`; сборка ветки без зондов; сохранение отчёта без потери патчей); проверить замороженным `select_test.go`.

## 5. CLI (`cmd/fibe`)

- [ ] 5.1 Добавить чистые функции `formatEvent(run.Event) string`, `exitCodeFor(run.Status) int` и `selectHint(*run.RunReport) string`, печать прогресса в `stderr` из `fibe run`, подсказку `fibe select <task-id>` при `JUDGE_UNAVAILABLE`; проверить замороженным `cmd/fibe/main_test.go`.
- [ ] 5.2 Добавить подкоманду `fibe select [флаги] <task-id>` (`--repo`, `--spec`, `--timeout`, `--json`, либо `--id`) и строку в `printUsage`; проверить `go build ./... && go vet ./...` и `./fibe select` без аргументов (ошибка с кодом `2`).

## 6. Контракт и итоговая проверка

- [ ] 6.1 Записать в `DECISIONS.md` запись `D-011` (статус `JUDGE_UNAVAILABLE`, учёт отказов в `PaidCalls`, `fibe select` только для `JUDGE_UNAVAILABLE` и под тем же потолком `MaxPaidCalls` без повышения); проверить `go build ./... && go vet ./... && go test -count=1 ./...`.

## Workflow follow-up

- Приёмка ветки `fibe/improve-ux-and-resilience`, ревью двумя моделями, слияние в `main`, пересборка `./fibe` (`go build -o ./fibe ./cmd/fibe`).
- Живая проверка: `./fibe run` показывает прогресс в `stderr`; `fibe select` допрогоняет выбор по сохранённым патчам.
- `openspec archive improve-ux-and-resilience --yes`.
