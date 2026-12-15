# Tasks

## 1. Ядро

- [x] 1.1 Модель и платность в событиях старта, токены шага; `go test ./internal/core/run ./internal/core/swarm` по сценариям дельты `cli-run`
- [x] 1.2 Терминал печатает то же, что раньше; `go test ./cmd/fibe`

## 2. Приложение

- [ ] 2.1 Панель и карточка: модель, `paid`, токены, контекст только когда известен; `scripts/check-gui.sh`

## 3. Проверка целиком

- [ ] 3.1 Гейт: `go build ./... && go vet ./... && go test -count=1 ./...`, `scripts/check-gui.sh`, `openspec validate agent-models --strict`
- [ ] 3.2 Живая проверка в окне: у планировщика, автора тестов и идущего кандидата видна модель; итог записан в change

## Workflow follow-up

- Архивировать после `advisory-reviewers`: дельта `desktop-app` написана поверх её редакции требования «Панель агентов».
