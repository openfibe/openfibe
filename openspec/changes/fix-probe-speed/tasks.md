# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/selector/probe_filter_test.go`.

## 1. Фильтр по тестам файла зонда (`selector`)

- [ ] 1.1 Неэкспортируемая `probeRunFilter(src []byte) (string, bool)` на `go/parser` (design §1); проверить замороженным `internal/core/selector/probe_filter_test.go`: `Test*`, `Fuzz*`, `Example*` без получателя — в шаблоне в порядке объявления (`^(TestA|FuzzB|ExampleC)$`), метод `func (s) TestX`, вспомогательная функция и `TestMain` — нет; файл только с `TestMain` — `"^$", true`; файл без тестовых функций — `"^$", true`; синтаксическая ошибка — `ok == false`; имя не из ASCII — в шаблоне как есть.
- [ ] 1.2 Команда ячейки в `RunBlindProbes`: `go test -count=1 -run '<шаблон>' <пакет>` при `ok`, прежняя команда иначе; фильтр считается один раз на файл (design §2); проверить тем же файлом через `RunBlindProbes` в модуле с существующим падающим тестом пакета: проходящий зонд — `pass`; зонд с падающим и проходящим тестами — `fail`; падающий подтест — `fail`; `Example*` с неверным `// Output:` — `fail`; зонд без тестовых функций — `pass`; неразбираемый зонд — в `SkippedFiles` со всеми ячейками `compile_error`, соседний корректный зонд — `pass`.

## 2. Документы и итоговая проверка

- [ ] 2.1 `DECISIONS.md`: запись `D-018` (design §5); проверить `go build ./... && go vet ./... && go test -count=1 ./...`.

## Workflow follow-up

- Приёмка ветки `fibe/fix-probe-speed`, ревью двумя моделями, слияние в `main`, пересборка `./fibe`.
- Живая проверка — на первом прогоне следующего change'а с зондами: длительность шага `probes` по событиям в `.err` (ожидание — минуты, а не 15–20).
- `openspec archive fix-probe-speed --yes`; в `HANDOFF.md` пункт 1 приоритета 1 закрыт.
