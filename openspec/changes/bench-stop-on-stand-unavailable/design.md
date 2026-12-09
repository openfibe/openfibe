# Design

## Context

`run.Engine.runTask` опрашивает стенд (`e.prober.Probe`) для профиля вида `local_stand` и при сбое возвращает `nil, fmt.Errorf("query local model server: %w", err)`; при отменённом контексте — ошибку прерывания. `bench.Run` идёт по задачам: снимок (`TaskSnapshot`), `RunTask`, запись результата; любая ошибка задачи записывается в результат, и цикл продолжается; при отменённом контексте задача получает статус `INTERRUPTED`, цикл останавливается. `cmdBench` возвращает 130 при `res.Interrupted`, иначе сравнивает с эталоном и печатает сводку.

## Goals / Non-Goals

**Goals:**
- бенч не выдаёт пропавший стенд за серию ошибочных задач;
- ошибка прерванной задачи читается как прерывание.

**Non-Goals:**
- ожидание стенда, повтор задачи, продолжение бенча в том же каталоге.

## Decisions

### 1. Различимая ошибка в `run`

`var ErrStandUnavailable = errors.New("query local model server")` в `internal/core/run`. Ветка сбоя опроса в `runTask` и такая же в планировании (`plan.go`, `buildPlan`): `return nil, fmt.Errorf("%w: %w", ErrStandUnavailable, err)` — текст тот же, что сейчас, цепочка исходной ошибки сохранена. Ветки отменённого контекста стоят раньше и не меняются.

### 2. Остановка в `bench.Run`

`Result.StandUnavailable bool` с тегом `json:"stand_unavailable"`. После `RunTask`, когда контекст не отменён и `errors.Is(runErr, run.ErrStandUnavailable)`: задача записывается как обычно (ошибка в `error`), `res.StandUnavailable = true`, вызывается `OnTaskDone`, `bench.json` сохраняется, цикл прерывается. `Run` возвращает результат без ошибки. При отменённом контексте действует прежняя ветка прерывания, `StandUnavailable` не ставится.

### 3. Ошибка прерванной задачи

В ветке `ctx.Err() != nil` после задачи: если ошибка задачи (снимка или `RunTask`) — отмена (`errors.Is(err, context.Canceled)`), `Error` результата заменяется на `run interrupted: context canceled`. Другая ошибка сохраняет свой текст, пустой `Error` остаётся пустым. Ошибки `TaskSnapshot` оборачивают ошибку git через `%w`, поэтому отмена в них распознаётся.

### 4. Команда

`cmdBench`, сразу после проверки `res.Interrupted`: при `res.StandUnavailable` — строка в `stderr`

`fibe bench: model server unavailable: stopped at task <id> (<i> of <total>); rerun with --only <id>,<id>,…`

и код 1. `<id>` — последняя записанная задача (`res.Tasks[len-1]`), `<i>` — её номер с единицы среди отобранных задач, список — отобранные задачи начиная с неё, через запятую без пробелов. Сводка, JSON (и с `--json`) и сравнение с эталоном не печатаются — как при прерывании.

### 5. Тесты (пишет оркестратор, заморожены)

- `internal/core/run/stand_unavailable_test.go` — два новых сценария `stand-profiles`, для `RunTask` и `PlanTask`;
- `internal/core/bench/stand_unavailable_test.go` — сценарии `bench` на заглушке `TaskRunner` и состав `bench.json`;
- `cmd/fibe/bench_stand_test.go` — «Код выхода и сообщение», «Сводка и сравнение при остановке», «Стенд пропал на последней задаче».

## Risks / Trade-offs

- Кратковременный сбой опроса (один таймаут) останавливает многочасовой бенч → приемлемо: сообщение даёт готовый список для `--only`; ожидание — отдельное решение.
- Стенд, пропавший посреди задачи, стоит одной ошибочной задачи в результатах → названо в «Чего не делаем».
