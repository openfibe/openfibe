## 1. Флаги песочницы

- [x] 1.1 Обновить ожидание GOFLAGS в TestSbxRunArgs и убедиться, что на прежнем коде падает именно эта проверка.
- [x] 1.2 Добавить -trimpath в runArgs, уточнить комментарий о путях и проверить go test -count=1 ./internal/core/sandbox.

## 2. Проверка

- [x] 2.1 Собрать в Docker две копии по разным путям, записать размеры общего кэша и проверить отсутствие повторной компиляции пакетов.
- [x] 2.2 Явно отключить -trimpath в TestRealDiagnostics и проверить два прогона подряд при сохранённом go env -w GOFLAGS=-trimpath.
- [x] 2.3 Проверить с явным -trimpath=false два интеграционных теста разбора путей vet в пакете run (TestAuthorCorrection и TestSelectAfterCorrection).
- [x] 2.4 Убедиться, что scripts/check-go.sh и строгая проверка OpenSpec проходят.
