# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/selector/unavailable_test.go`, `internal/core/run/progress_test.go`, `internal/core/run/resilience_test.go`, `internal/core/run/select_test.go`, `cmd/fibe/main_test.go`; правки по ревью — `internal/core/run/select_fix_test.go`, `internal/core/selector/reason_utf8_test.go`, `internal/core/run/select_fix2_test.go`, `internal/core/run/select_fix3_test.go`.

## 1. Распознавание отказа платного агента (`selector`)

- [x] 1.1 Добавить `selector.ErrAgentUnavailable` и проверку `IsError || TimedOut` сразу после `exec.Run` в `Judge` и `RunBlindProbes` (до разбора JSON и сбора файлов зондов); проверить `go test -count=1 ./internal/core/selector` (замороженный `unavailable_test.go` и существующие тесты).

## 2. Хуки кандидатов (`swarm`)

- [x] 2.1 Добавить в `BestOfNOptions` поля `OnCandidateStart func(index int, lens Lens)` и `OnCandidateDone func(CandidateResult)`, вызывать их в `RunBestOfN` (старт — после захвата слота, итог — после `runOne`); проверить `go test -count=1 ./internal/core/swarm`.

## 3. События, статус `JUDGE_UNAVAILABLE` и данные для повторного выбора (`run`)

- [x] 3.1 Добавить `Event`, `EventKind`, `Stage`, `RunSpec.OnEvent` и последовательный эмиттер; эмитить `stage_start` для `preflight`/`swarm`/`probes`/`judge`/`repair`/`escalate`/`branch`, `candidate_start`/`candidate_done` (через хуки `swarm`, для repair и эскалации — из `run`) и `task_done` на каждом возврате после создания отчёта; проверить замороженным `progress_test.go`.
- [x] 3.2 Добавить `StatusJudgeUnavailable`, поля `RunReport` `BaseSHA`, `FrozenSHA`, `MaxPaidCalls`, `JudgeUnavailable`, `ProbesUnavailable`, запись `task.md` в `RunDir`; при `ErrAgentUnavailable` от зондов — продолжать без зондов, от судьи (основного и repair) — `JUDGE_UNAVAILABLE` без ошибки и без `repair(1)`/эскалации; проверить замороженным `resilience_test.go` и существующими `run_test.go`/`escalate_test.go`.

## 4. Повторный выбор (`run.SelectTask`)

- [x] 4.1 Добавить `SelectSpec` и `Engine.SelectTask` по `design.md` §6 (только статус `JUDGE_UNAVAILABLE`; проверки до вызова судьи, включая бюджет без повышения и `Cross-Family`; подгрузка только тех патчей, на которые ссылается `report.json`; сборка ветки без зондов; сохранение отчёта без потери патчей); проверить замороженным `select_test.go`.

## 5. CLI (`cmd/fibe`)

- [x] 5.1 Добавить чистые функции `formatEvent(run.Event) string`, `exitCodeFor(run.Status) int` и `selectHint(*run.RunReport) string`, печать прогресса в `stderr` из `fibe run`, подсказку `fibe select <task-id>` при `JUDGE_UNAVAILABLE`; проверить замороженным `cmd/fibe/main_test.go`.
- [x] 5.2 Добавить подкоманду `fibe select [флаги] <task-id>` (`--repo`, `--spec`, `--timeout`, `--json`, либо `--id`) и строку в `printUsage`; проверить `go build ./... && go vet ./...` и `./fibe select` без аргументов (ошибка с кодом `2`).

## 6. Контракт и итоговая проверка

- [x] 6.1 Записать в `DECISIONS.md` запись `D-011` (статус `JUDGE_UNAVAILABLE`, учёт отказов в `PaidCalls`, `fibe select` только для `JUDGE_UNAVAILABLE` и под тем же потолком `MaxPaidCalls` без повышения); проверить `go build ./... && go vet ./... && go test -count=1 ./...`.

## 7. Правки по ревью двумя моделями (голова `8497b30`)

- [x] 7.1 `SelectTask`: `report.RunDir` = каталог, из которого прочитан отчёт; запись только `report.json` и `judge.json` (патчи, логи гейта и `task.md` не трогаются); матрица `probes` и `wall_sec` исходного прогона сохраняются; при `report.Repair != nil` судья получает только repair-кандидата; проверить замороженным `internal/core/run/select_fix_test.go`.
- [x] 7.2 `selector`: причина отказа обрезается по рунам, а не по байтам (валидный UTF-8); `RunTask`: событие `task_done` при `JUDGE_UNAVAILABLE` несёт причину отказа; проверить замороженными `internal/core/selector/reason_utf8_test.go` и `select_fix_test.go`.

## 8. Правки по повторному ревью (голова `cb46a60`)

- [x] 8.1 `SelectTask`: после ответа судьи любой сбой (победитель не найден, сборка ветки, некорректный вердикт) — статус `NEEDS_HUMAN`, пустой `judge_unavailable`, ошибка в `error`; при `report.Repair != nil` и красном/DQ repair или нечитаемом `repair1.patch` — ошибка с упоминанием `repair` до вызова судьи; проверить замороженным `internal/core/run/select_fix2_test.go`, `internal/core/run/select_fix3_test.go`.

## 9. Правки по третьему ревью (голова `9dc0ad8`)

- [x] 9.1 `SelectTask`: некорректный ответ доступного судьи (ошибка `selector.Judge` без `ErrAgentUnavailable`) — статус `NEEDS_HUMAN`, пустой `judge_unavailable`, ошибка в `error`, как в `RunTask`; проверить замороженным `internal/core/run/select_fix3_test.go`.

## Workflow follow-up

- Приёмка ветки `fibe/improve-ux-and-resilience`, ревью двумя моделями, слияние в `main`, пересборка `./fibe` (`go build -o ./fibe ./cmd/fibe`).
- Живая проверка: `./fibe run` показывает прогресс в `stderr`; `fibe select` допрогоняет выбор по сохранённым патчам.
- `openspec archive improve-ux-and-resilience --yes`.
