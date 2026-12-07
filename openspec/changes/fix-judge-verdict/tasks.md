## 1. Тесты (RED)

- [x] 1.1 `selector`: промпт судьи содержит требование `по-русски` (сценарий «Промпт задаёт язык вердикта»)
- [x] 1.2 `selector`: код выхода `1` с пустым ответом и с текстом `network error` → `ErrAgentUnavailable`, текст содержит `код выхода 1`, длинный текст обрезан до 300 рун; код `1` с корректным JSON — вердикт без ошибки; код `0` с мусором — по-прежнему не недоступность
- [x] 1.2a `run`: судья роя с кодом `1` и `network error` → `JUDGE_UNAVAILABLE` без ошибки, `judge_unavailable` содержит `код выхода 1`
- [x] 1.3 `run`: отказ судьи repair-кандидата — `JUDGE_UNAVAILABLE`, `report.Judge` и `judge.json` несут вердикт роя `all_incomplete`
- [x] 1.4 `run`: ошибка разбора судьи repair-кандидата — ошибка выполнения, `report.Judge` и `judge.json` = вердикт роя
- [x] 1.4a `run`: прерывание на судье repair-кандидата — `INTERRUPTED`, `report.Judge` и `judge.json` = вердикт роя
- [x] 1.5 `run`: каталог на месте `judge.json` — ошибка `ErrSaveArtifacts` с `judge.json`, `report.json` записан с `judge`; то же для `fibe select`
- [x] 1.6 `run`: повторный отказ судьи в `fibe select` после отказа на repair — `JUDGE_UNAVAILABLE`, `report.Judge` и `judge.json` = вердикт роя (сценарий «Повторный отказ судьи в fibe select»; ревью 8edcf6b)

## 2. Реализация (GREEN)

- [x] 2.1 Промпт судьи: строка о языке `summary`/`defects`
- [x] 2.2 `Judge`: ненулевой код выхода и неразбираемый ответ → `ErrAgentUnavailable` с причиной `код выхода <N>`
- [x] 2.3 `run`: `report.Judge = verdict` сразу после ответа судьи роя; `judgeUnavailable` не обнуляет `Judge`
- [x] 2.4 `saveArtifacts` и `saveSelectArtifacts`: `judge.json` через `writeOrRemove`, сбой — в ошибку сохранения
- [x] 2.6 `DECISIONS.md`: запись D-024 об изменениях контракта судьи (ревью 8edcf6b)
- [x] 2.5 `go build ./... && go vet ./... && go test -count=1 ./...` зелёные
