## 1. Тесты (RED)

- [x] 1.1 `cmd/fibe`: `fibe select demo --repo <каталог> --json` применяет флаги (вывод — JSON или ошибка про каталог `<каталог>`, а не про `.`); `fibe select demo other` и `fibe select --id a b` → код `2` со словом `лишние`
- [x] 1.2 `cmd/fibe`: `printCmdError` — текст с именем команды без второго префикса; без имени — с префиксом
- [x] 1.3 `swarm`: при ошибке исполнителя кандидата `OnCandidateDone` не вызывается для него
- [x] 1.4 `run`: ошибка `repair(1)` и эскалации — нет события `candidate_done` с номером `0` или пустым ракурсом; `repair_error` содержит текст ошибки `repair(1)`; последнее событие — завершение задачи с текстом ошибки
- [x] 1.5 `cmd/fibe`: сводка печатает `repair(1): ошибка:` при непустом `RepairError`; `fibe select demo --bogus` → код `2`

## 2. Реализация (GREEN)

- [x] 2.1 `parseSelectArgs` и его использование в `cmdSelect`
- [x] 2.2 `printCmdError` в `cmdRun` и `cmdSelect`
- [x] 2.3 Условие `OnCandidateDone` в `swarm.BestOfN` и его комментарий; `em.candDone` для `repair(1)` и эскалации только без ошибки
- [x] 2.3a `RunReport.RepairError` и строка сводки
- [x] 2.4 `go build ./... && go vet ./... && go test -count=1 ./...` зелёные

## 3. Правки по ревью f6183b3

- [x] 3.1 `cmd/fibe`: ошибка ядра с именем команды печатается `cmdSelect` и `cmdRun` с одним префиксом — тесты на уровне команды (`select_args_fix1_test.go`; возврат старой печати их роняет)
- [x] 3.2 `DECISIONS.md`: запись D-027

