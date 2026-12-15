# Tasks

## 1. Ядро

- [x] 1.1 Очередь: порядок, отмена, повторное освобождение; `go test -race ./internal/core/executor`
- [x] 1.2 Рой: гейты по одному, код одновременно, `cli` держит очередь целиком; тесты на стабах `Executor` по сценариям `project-toolchain` и `swarm-execution`, `go test -race ./internal/core/swarm`
- [x] 1.3 `terminal` и срок агента: сценарии `native-executor` с короткими сроками; `go test -race ./internal/core/native/...`
- [x] 1.4 События ожидания и начала гейта, строки в терминале: сценарии `cli-run`; `go test ./internal/core/run ./cmd/fibe`

## 2. Приложение и тексты

- [ ] 2.1 Действие кандидата в панели и на карточке, подпись поля; `vitest` по сценариям `desktop-app`, `scripts/check-gui.sh`
- [x] 2.2 Описание `start_swarm` и README: по одной идут команды, а не кандидаты; `go test ./internal/core/chat ./cmd/fibe`

## 3. Проверка целиком

- [ ] 3.1 Гейт: `go build ./... && go vet ./... && go test -count=1 ./...`, `scripts/check-gui.sh`, `openspec validate serial-commands --strict`
- [ ] 3.2 Живая проверка на копии Java-проекта с `serial: true`: два кандидата пишут код одновременно, проверки не пересекаются, ожидание видно в панели; время прогона сравнено с 2026-12-15 и записано в change

## Workflow follow-up

- Архивировать после `swarm-unknown-toolchain`: требование «Кандидаты по одному» и сценарий о `serial` вводит он.
