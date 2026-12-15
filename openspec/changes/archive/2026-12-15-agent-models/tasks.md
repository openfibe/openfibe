# Tasks

## 1. Ядро

- [x] 1.1 Модель и платность в событиях старта, токены шага; `go test ./internal/core/run ./internal/core/swarm` по сценариям дельты `cli-run`
- [x] 1.2 Терминал печатает то же, что раньше; `go test ./cmd/fibe`

## 2. Приложение

- [x] 2.1 Панель и карточка: модель, `paid`, токены, контекст только когда известен; `scripts/check-gui.sh`

## 3. Проверка целиком

- [x] 3.1 Гейт: `go build ./... && go vet ./... && go test -count=1 ./...`, `scripts/check-gui.sh`, `openspec validate agent-models --strict`
- [x] 3.2 Живая проверка в окне: у планировщика, автора тестов и идущего кандидата видна модель; итог записан в change
  - 2026-12-15, рой на копии Java-проекта, сборка `2acb2ee`: планировщик — `sonnet`, `paid`, 55 212 / 1 280 токенов; автор тестов и оба идущих кандидата — `qwen/qwen4-35b-a3b` с контекстом. «model unknown» и «context unknown» у роя нет.

## Workflow follow-up

- Архивировать после `advisory-reviewers`: дельта `desktop-app` написана поверх её редакции требования «Панель агентов».
