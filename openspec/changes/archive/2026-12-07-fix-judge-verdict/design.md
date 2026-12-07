## Context

Судья вызывается в `selector.Judge`: промпт собирается в `strings.Builder`, ответ берётся из `StructuredOutput` или `ResultText` и разбирается `json.Unmarshal`. `CLIExecutor.Run` при ненулевом коде выхода возвращает `ExecResult` с `ExitCode > 0` без ошибки. `IsError` берётся из JSON-конверта `claude`, и при пустом выводе он `false`. Отказ распознаётся только по `IsError || TimedOut`.

В `run.Engine.Run` вердикт судьи роя лежит в локальной переменной `verdict`. `report.Judge = verdict` выполняется после блока `repair(1)`. Выходы из блока (отказ или ошибка судьи repair-кандидата, прерывание) возвращают отчёт без вердикта. `judgeUnavailable` дополнительно ставит `report.Judge = nil`.

`saveArtifacts` (`run.go`) и `saveSelectArtifacts` (`select.go`) пишут `judge.json` через `_ = os.WriteFile`.

## Goals / Non-Goals

**Goals:** четыре правки из proposal; поведение остальных путей не меняется.

**Non-Goals:** `task.md`, зонды, проверка языка ответа, очистка `judge.json` прошлого прогона, если в этом прогоне судья не вызывался.

## Decisions

1. **Промпт.** Перед итоговой инструкцией о `verdict` добавляется строка: «Пиши `summary` и `defects` по-русски; `verdict`, `winner`, `status` — значения схемы, не переводи их.» Тест ловит промпт стабом исполнителя и проверяет подстроку `по-русски`.
2. **Недоступность по коду выхода.** В `Judge` после неудачного `json.Unmarshal`: если `execRes.ExitCode != 0`, вернуть `fmt.Errorf("судья недоступен: %w: %s", ErrAgentUnavailable, exitReason(execRes))`, где `exitReason` — `код выхода <N>` плюс `: <текст>`, если `ResultText` непуст; текст обрезается по рунам до 300, как в `agentUnavailableReason`. Пустой `raw` при ненулевом коде идёт тем же путём, потому что `json.Unmarshal` пустого среза — ошибка.
3. **Вердикт роя.** `report.Judge = verdict` сразу после успешного ответа судьи роя, то есть ветки `err == nil` первого вызова `selector.Judge`. `judgeUnavailable` больше не трогает `report.Judge`. На первом вызове он и так `nil`, на вызове для repair-кандидата в нём остаётся вердикт роя. Присваивание после блока `repair` остаётся: оно ставит вердикт судьи repair-кандидата или синтетический вердикт `--cheap`.
4. **`judge.json`.** В обеих функциях — `writeOrRemove(path, jBytes)`, ошибка добавляется в `errs` (`saveArtifacts`) или объединяется с ошибкой `report.json` через `errors.Join` (`saveSelectArtifacts`). `report.json` пишется в любом случае.

## Risks / Trade-offs

- [Временный сбой сети, который раньше давал ошибку выполнения, теперь даёт `JUDGE_UNAVAILABLE` и подсказку `fibe select`] → это и есть цель: повторный выбор без перезапуска роя.
- [Ответ с ненулевым кодом, но мусорным JSON, тоже станет недоступностью] → такой ответ — не вердикт; при коде `0` поведение прежнее.
