# Tasks

## 1. Ядро

- [x] 1.1 `Profile.ExecutorName()` и её вызов в `Dispatch`, `swarm`, `run`, `doctor`; тесты по сценариям `stand-profiles`, `native-executor`, `swarm-execution`, `decision-journal` — `go test ./internal/core/config ./internal/core/executor ./internal/core/swarm ./internal/core/run`

## 2. Приложение и документы

- [x] 2.1 Подпись и порядок выбора в форме локального профиля, тест формы — `scripts/check-gui.sh`
- [x] 2.2 README, `examples/profiles.cli.yaml` с явным `executor: cli`, `examples/profiles.native.yaml`; тест примеров

## 3. Проверка целиком

- [x] 3.1 Гейт: `go build ./... && go vet ./... && go test -count=1 ./...`, `scripts/check-gui.sh`, `openspec validate native-executor-default --strict`
