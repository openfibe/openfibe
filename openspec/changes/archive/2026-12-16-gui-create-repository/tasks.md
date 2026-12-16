# Tasks

## 1. Ядро

- [x] 1.1 `gitx.CanInit` и `gitx.Init`, тесты по сценариям «Создание репозитория» — `go test ./internal/core/gitx`

## 2. Приложение

- [x] 2.1 `AppAPI.CanCreateRepository` и `AppAPI.CreateRepository`, привязки, тесты — `go test ./internal/app` в `gui/`
- [x] 2.2 Вопрос в `ProjectBar`, ошибки без `RuntimeError:`, тесты `vitest`
- [x] 2.3 README, «Desktop app»

## 3. Проверка целиком

- [x] 3.1 `go build ./... && go vet ./... && go test -count=1 ./...`, `scripts/check-gui.sh`, `openspec validate gui-create-repository --strict`
