# Tasks

## 1. Эскалация `escalate(1)` и критик-консультант (`swarm`, `run`, `cmd/fibe`)

- [ ] 1.1 Добавить `EscalateOptions` и `Runner.RunEscalate` в `internal/core/swarm/swarm.go` (чистый `worktree` от `FrozenBase`, передача `Feedback`, проверка `gate.VerifyManifest` и `gate.Run`); проверить `go test -count=1 ./internal/core/swarm`.
- [ ] 1.2 Добавить в `internal/core/run/run.go` дефолты `MaxPaidCalls`, цепочку `repair(1) → escalate(1)`, поля `RunReport.{Escalated, Escalation, AuthorFamily, AdvisoryCritic}`, бесплатный локальный кросс-критик-консультант без `veto` и сохранение `escalate.patch` / `escalate.gate.log` / `advisory_critic.txt`; проверить прохождением замороженных тестов `go test -count=1 ./internal/core/run`.
- [ ] 1.3 Обновить `printRunSummary` в `cmd/fibe/main.go` для вывода `AuthorFamily`, `Escalated` и наличия `AdvisoryCritic`; проверить `go build ./... && go vet ./... && go test -count=1 ./...`.
