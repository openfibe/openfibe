# Spec Delta

## ADDED Requirements

### Requirement: Сводка `fibe run` сообщает о проигнорированных изменениях `probe_author`
Если в отчёте прогона заполнен список `probes.tampered_files`, текстовая сводка `fibe run` SHALL содержать одну строку со словом `проигнорированы` и всеми путями из этого списка. В выводе `--json` список доступен как поле `probes.tampered_files` отчёта.

#### Scenario: Есть проигнорированные изменения
- **WHEN** отчёт содержит `probes.tampered_files` с путями `a/fibe_probe_01_test.go` и `b/util.go`
- **THEN** строка сводки MUST содержать `проигнорированы`, `a/fibe_probe_01_test.go` и `b/util.go`

#### Scenario: Проигнорированных изменений нет
- **WHEN** список `probes.tampered_files` пуст либо зонды в прогоне не запускались
- **THEN** сводка MUST NOT содержать строки со словом `проигнорированы`
