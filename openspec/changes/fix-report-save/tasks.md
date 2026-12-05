# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/run/save_partial_test.go`, `internal/core/run/save_sentinel_test.go`, `cmd/fibe/select_hint_note_test.go`.

## 1. Сбой сохранения распознаётся программно (`run`)

- [x] 1.1 `ErrSaveArtifacts` и `saveJoin` с `%w: %w` (design §1); в `select.go` — `errors.Is(ret, ErrSaveArtifacts)` вместо сравнения ошибок (design §3); проверить замороженным `internal/core/run/save_sentinel_test.go` (сбой записи `report.json` при `JUDGE_UNAVAILABLE` в `fibe run`, при прерывании `fibe run` и `fibe select`, при ошибке шага — `errors.Is(err, ErrSaveArtifacts)` и исходная ошибка распознаётся; каталог прогона нельзя создать — тоже `ErrSaveArtifacts`; ошибка пути при удавшейся записи — не сбой сохранения; `task_done` прерванного `fibe select` при удавшейся записи — без текста сбоя сохранения; `saveArtifacts(`/`saveSelectArtifacts(` в исходниках вне комментариев — только в объявлениях).

## 2. `report.json` при сбое записи файла кандидата (`run`)

- [x] 2.1 `saveArtifacts` собирает ошибки записи `c<N>.patch`/`c<N>.gate.log` и всегда доходит до `report.json` (design §2); проверить замороженным `internal/core/run/save_partial_test.go` (не записался `c1.patch` — `report.json`, `c1.gate.log` и файлы c2, c3 на диске, ошибка называет сбой сохранения и `c1.patch`; не записался `c2.gate.log` — `report.json` и `c2.patch` на диске; не записались `c1.patch` и `report.json` — ошибка называет оба файла).

## 3. Подсказка с предупреждением (`cmd/fibe`)

- [x] 3.1 `unsavedReportNote`, `writeSelectHint` и их вызовы в `cmdRun`/`cmdSelect` (design §4); проверить замороженным `cmd/fibe/select_hint_note_test.go` (`JUDGE_UNAVAILABLE` + сбой сохранения, в том числе вместе с отменой контекста, — строка `Внимание: артефакты прогона сохранены не полностью` с `2 из 4` и путём к `report.json` перед строкой `fibe select add-x`; `JUDGE_UNAVAILABLE` без ошибки и с ошибкой без сбоя сохранения — подсказка без предупреждения; другой статус со сбоем сохранения — пустой вывод; `rep == nil` — пустой вывод; в `main.go` два вызова `writeSelectHint(os.Stderr, rep, err)` и нет прямых вызовов `selectHint(` вне `writeSelectHint`; `runExitCode` для `JUDGE_UNAVAILABLE` + ошибка без прерывания → `1`).

## 4. Контракт и итоговая проверка

- [x] 4.1 Записать в `DECISIONS.md` запись `D-015` и пометки «закрыто в D-015» в follow-up'е ревью D-014 (design §6); проверить `go build ./... && go vet ./... && go test -count=1 ./...`.

## Workflow follow-up

- Приёмка ветки `fibe/fix-report-save`, ревью двумя моделями, слияние в `main`, пересборка `./fibe`.
- `openspec archive fix-report-save --yes`.
