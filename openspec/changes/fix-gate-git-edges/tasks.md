## 1. Тесты (RED)

- [x] 1.1 `selector`: `isBuildFailure` — строка лога теста с `build failed` / `[setup failed]` внутри → `false`; итоговые строки с табом и с пробелом → `true` (сценарии «Тест печатает…», «Пакет не собрался»)
- [x] 1.2 `selector`: `shellQuote` (в том числе `a'b`), `probeCellCmd` (кавычки у каталога, `.` для корня, фильтр `-run`); зонд в каталоге с `;touch $FIBE_PROBE_MARK` — маркер не создаётся
- [x] 1.3 `gitx`: `parseNameStatus` — неизвестный статус → ошибка со статусом и путём; пустой статус в середине → ошибка; обрезанный вывод → ошибка

## 2. Реализация (GREEN)

- [x] 2.1 `buildFailureRe` и `isBuildFailure`
- [x] 2.2 `shellQuote`, `probeCellCmd` и их использование в цикле ячеек
- [x] 2.3 `parseNameStatus` в `gitx` с ошибкой на неизвестный статус; `ChangesSince` использует её
- [x] 2.4 Follow-up'ы D-018 (1), (4) и D-013 (3) отмечены закрытыми в `DECISIONS.md`
- [x] 2.5 `go build ./... && go vet ./... && go test -count=1 ./...` зелёные

## 3. Правки по ревью d034574

- [ ] 3.1 `selector`: `buildFailureRe` — путь пакета `.+` вместо `\S+` (сценарий «Зонд в каталоге с пробелом»; тесты `probe_edges_fix1_test.go`)
- [ ] 3.2 `gitx`: тест пустого статуса в середине вывода (`changes_status_fix1_test.go`) зелёный
- [ ] 3.3 `go build ./... && go vet ./... && go test -count=1 ./...` зелёные

