# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/gitx/changes_test.go`, `internal/core/selector/probe_collection_test.go`, `internal/core/run/probe_collection_test.go`, `cmd/fibe/probe_note_test.go`.

## 1. Перечень изменений рабочей копии (`gitx`)

- [ ] 1.1 Добавить `WorkspaceChanges` и `(*Workspace).ChangesSince` (design §1); проверить замороженным `internal/core/gitx/changes_test.go` (новый неотслеживаемый файл, изменённый и удалённый файлы базы, файл, закоммиченный в рабочей копии, сортировка путей) и `go test -count=1 ./internal/core/gitx`.

## 2. Сбор зондов (`selector`)

- [ ] 2.1 `RunBlindProbes`: собирать зондами только `Added` по шаблону `fibe_probe_*_test.go` относительно `FrozenBase`, заполнять `ProbeMatrix.TamperedFiles`, дополнить промпт `probe_author` (design §2–§4); проверить замороженным `internal/core/selector/probe_collection_test.go` (старый зонд в базе не попадает в матрицу; переписанный, удалённый и переименованный файлы базы — в `TamperedFiles`; только нарушения — пустая матрица без ошибки; файл, закоммиченный агентом, считается новым; одноимённый зонд в другом и в новом каталоге — новый; не-зонд и файл под `.gitignore` не собираются; промпт содержит `зонды прошлых задач`) и существующими тестами пакета.

## 3. Сквозное поведение (`run`)

- [ ] 3.1 Убедиться, что прогон с переписанным зондом базы собирает ветку без подмены и пишет `probes.tampered_files` в `report.json` (изменений в `run` не ожидается); проверить замороженным `internal/core/run/probe_collection_test.go` (промпт судьи содержит только новый зонд; в ветке `fibe/<id>` старый зонд совпадает с базой, новый добавлен коммитом зондов).

## 4. Сводка CLI (`cmd/fibe`)

- [ ] 4.1 Добавить `probeTamperNote` и печать строки в `printRunSummary` (design §5); проверить замороженным `cmd/fibe/probe_note_test.go` и `go build ./... && go vet ./...`.

## 5. Контракт и итоговая проверка

- [ ] 5.1 Записать в `DECISIONS.md` запись `D-013` (design §6); проверить `go build ./... && go vet ./... && go test -count=1 ./...`.

## Workflow follow-up

- Приёмка ветки `fibe/fix-probe-collection`, ревью двумя моделями, слияние в `main`, пересборка `./fibe`.
- Живая проверка — на первом прогоне следующего change'а пересобранным `./fibe` (прогон самого этого change'а идёт старым бинарником): `probes.file_names` в `report.json` содержит только файлы, созданные `probe_author` в этом прогоне, зонды из `main` отсутствуют.
- `openspec archive fix-probe-collection --yes`.
