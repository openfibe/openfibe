# Tasks

## 1. Основа (пишет оркестратор)

- [ ] 1.1 Замороженные тесты design §3, RED по поведению на базе
- [ ] 1.2 Черновик выполнимости: `go build ./... && go vet ./... && go test -race -count=1 -timeout 40m ./...` зелёный

## 2. Код (рой)

- [ ] 2.1 Правило о замороженных тестах в `swarm.go` и `planner.go` (design §1): `go test ./internal/core/swarm ./internal/core/planner`
- [ ] 2.2 `rm` для своих файлов в `terminal` (design §2): `go test ./internal/core/native/tools`

## 3. Проверка

- [ ] 3.1 Перебор обходов `terminal` (`.fibe/tools/terminal-fuzz_test.go.txt`) и мутации
- [ ] 3.2 Бесплатный бенч `expr`, два прогона: без просадки, временные файлы кандидатов не остаются в патчах
- [ ] 3.3 Ревью `code-reviewer` — «Да»

## 4. Документы

- [ ] 4.1 `README.md`: ограничения `terminal`
- [ ] 4.2 `DECISIONS.md`, архив change'а (после слияния)
