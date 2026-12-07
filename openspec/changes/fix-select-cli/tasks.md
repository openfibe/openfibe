## 1. Тесты (RED)

- [ ] 1.1 `cmd/fibe`: `fibe select demo --repo <каталог> --json` применяет флаги (вывод — JSON или ошибка про каталог `<каталог>`, а не про `.`); `fibe select demo other` и `fibe select --id a b` → код `2` со словом `лишние`
- [ ] 1.2 `cmd/fibe`: `printCmdError` — текст с именем команды без второго префикса; без имени — с префиксом
- [ ] 1.3 `swarm`: при ошибке исполнителя кандидата `OnCandidateDone` не вызывается для него
- [ ] 1.4 `run`: ошибка `repair(1)` и эскалации — нет события `candidate_done` с номером `0` или пустым ракурсом; `repair_error` содержит текст ошибки `repair(1)`; последнее событие — завершение задачи с текстом ошибки
- [ ] 1.5 `cmd/fibe`: сводка печатает `repair(1): ошибка:` при непустом `RepairError`; `fibe select demo --bogus` → код `2`

## 2. Реализация (GREEN)

- [ ] 2.1 `parseSelectArgs` и его использование в `cmdSelect`
- [ ] 2.2 `printCmdError` в `cmdRun` и `cmdSelect`
- [ ] 2.3 Условие `OnCandidateDone` в `swarm.BestOfN` и его комментарий; `em.candDone` для `repair(1)` и эскалации только без ошибки
- [ ] 2.3a `RunReport.RepairError` и строка сводки
- [ ] 2.4 `go build ./... && go vet ./... && go test -count=1 ./...` зелёные
