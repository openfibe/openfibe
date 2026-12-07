## 1. Тесты (RED)

- [x] 1.1 `gitx`: `ReadStaged` — подмена на диске после `git add` (возвращается проиндексированное), ссылка в индексе → `ErrNotRegularFile`, путь не в индексе → `ErrNotRegularFile`, путь `a*b_test.go` рядом с `ab_test.go`
- [x] 1.2 `selector`: ссылка `fibe_probe_01_test.go` на файл хоста — в `SkippedFiles`, содержимого цели нет, обычный зонд оценён; ссылка на каталог — без ошибки, в `SkippedFiles`, матрица пуста
- [x] 1.3 `testauthor`: промпт содержит `Не создавай символические ссылки` (существующие тесты ссылок `fix1_regular_files_test.go` остаются зелёными)

## 2. Реализация (GREEN)

- [x] 2.1 `gitx.ErrNotRegularFile`, `Workspace.ReadStaged`
- [x] 2.2 `testauthor`: отбор и чтение через `ReadStaged`; правило в промпте
- [x] 2.3 `RunBlindProbes`: чтение зондов через `ReadStaged`, сортировка `SkippedFiles`
- [x] 2.4 Follow-up'ы D-019 отмечены закрытыми в `DECISIONS.md`
- [x] 2.5 `go build ./... && go vet ./... && go test -count=1 ./...` зелёные
