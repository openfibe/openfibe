# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/proc/cancel_test.go`, `internal/core/executor/cancel_test.go`, `internal/core/gate/cancel_test.go`, `internal/core/run/interrupt_test.go`, `internal/core/run/select_interrupt_test.go`, `cmd/fibe/signal_test.go`.

## 1. Отмена видна вызывающему (`proc`, `executor`, `gate`)

- [ ] 1.1 `proc.Run`: не запускать процесс на уже отменённом контексте; при завершении веткой `ctx.Done()` всегда возвращать `ctx.Err()` независимо от кода выхода (design §3); проверить замороженным `internal/core/proc/cancel_test.go` (скрипт с `trap 'exit 0' TERM`) и `go test -count=1 ./internal/core/proc`.
- [ ] 1.2 `executor.CLIExecutor.Run`: после `proc.Run` порядок «таймаут → отмена → код выхода»; при отмене — ошибка, для которой `errors.Is(err, context.Canceled)`, и `TimedOut == false` (design §4); проверить замороженным `internal/core/executor/cancel_test.go` (фальшивый `claude`, выходящий по `TERM` с кодом `3`) и существующим `TestCLIExecutorTimeoutKillsGroup`.
- [ ] 1.3 `gate.Run`: тот же порядок; при отмене — ошибка отмены вместо красного результата (design §4); проверить замороженным `internal/core/gate/cancel_test.go` и существующими тестами `./internal/core/gate`.

## 2. Статус `INTERRUPTED` в `RunTask` (`run`, `swarm`)

- [ ] 2.1 `swarm.RunBestOfN`: при отменённом контексте не вызывать `OnCandidateDone` для кандидата с ошибкой и не стартовать кандидата, дождавшегося слота после отмены (design §5); проверить `go test -count=1 ./internal/core/swarm` и сценарием «прерывание во время роя» из `internal/core/run/interrupt_test.go`.
- [ ] 2.2 `run`: добавить `StatusInterrupted`, проверку `ctx.Err()` после каждого шага `runTask` до классификации ошибки, сохранение отчёта без пустых кандидатов и возврат ошибки, оборачивающей `ctx.Err()`; до создания отчёта — `nil` и ошибка прерывания (design §6); проверить замороженным `internal/core/run/interrupt_test.go` (прерывание до предполётной проверки, во время роя в `--balanced` и `--quality`, зондов, судьи, судьи repair-кандидата, эскалации, критика-консультанта и сборки ветки после ответа судьи; событие `task_done`; `paid_calls`; отсутствие ветки и последующих вызовов исполнителя) и существующими тестами пакета.

## 3. Прерывание `SelectTask` (`run`)

- [ ] 3.1 `SelectTask`: при `err != nil && ctx.Err() != nil` после вызова судьи — статус остаётся `JUDGE_UNAVAILABLE`, `paid_calls + 1`, причина прерывания в `judge_unavailable`, ошибка прерывания; при ответе судьи и отменённом контексте — существующий путь `NEEDS_HUMAN`; после прерывания рабочая копия судьи убрана и следующий `SelectTask` доходит до судьи; отказ для статуса `INTERRUPTED` с его упоминанием в тексте (design §7); проверить замороженным `internal/core/run/select_interrupt_test.go` и существующими `select*_test.go`.

## 4. Сигналы и код выхода (`cmd/fibe`)

- [ ] 4.1 Добавить `signalContext`, `interruptSignals`, `runExitCode` и `130` в `exitCodeFor(run.StatusInterrupted)` (design §1–2); проверить замороженным `cmd/fibe/signal_test.go` (сигнал самому себе отменяет контекст, `onSignal` вызван один раз, повторный сигнал не убивает процесс; состав сигналов при заглушённом `SIGHUP`; таблица кодов выхода) и существующим `main_test.go`.
- [ ] 4.2 `cmdRun`, `cmdSelect`, `cmdDoctor`: контекст из `signalContext` вместо `context.Background()`, строка о начале остановки в `stderr`, код выхода через `runExitCode` (для `doctor` — `130` при отменённом контексте); проверить `go build ./... && go vet ./...` и отсутствием `context.Background()` в вызовах ядра (`grep -n "context.Background" cmd/fibe/main.go` — только аргумент `signalContext`).

## 5. Контракт и итоговая проверка

- [ ] 5.1 Записать в `DECISIONS.md` запись `D-012` (design §8); проверить `go build ./... && go vet ./... && go test -count=1 ./...` и `go test -race -count=1 ./internal/core/run ./internal/core/swarm ./internal/core/proc ./cmd/fibe`.

## Workflow follow-up

- Приёмка ветки `fibe/fix-signal-handling`, ревью двумя моделями, слияние в `main`, пересборка `./fibe` (`go build -o ./fibe ./cmd/fibe`).
- Живая проверка: запустить `./fibe run` на пробной задаче, нажать Ctrl-C во время роя — код выхода `130`, `pgrep -fl "claude|go test"` не показывает потомков прогона, `.fibe/runs/<id>/report.json` содержит `INTERRUPTED`; повторить с `--json` и Ctrl-C на шаге судьи — `paid_calls` учитывает вызов, `stdout` содержит валидный JSON-отчёт, строка `получен сигнал` — только в `stderr`.
- `openspec archive fix-signal-handling --yes`.
