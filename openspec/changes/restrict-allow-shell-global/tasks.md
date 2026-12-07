## 1. Тесты (RED)

- [x] 1.1 `skills`: скилл корня `agents`/`claude`, названный в `allow_shell`, — `ShellAllowed == false`, имя в `UnknownAllowShell`; глобальный — `true` (сценарий «Скилл репозитория в allow_shell»)
- [x] 1.2 `skills`: `Prepare` для такого скилла ставит заглушку, исполнитель shell не вызывается, предупреждение называет скилл и `~/.claude/skills`
- [x] 1.3 Обновить ожидания замороженных `TestDiscoverRootsShadowingAndProblems` и `TestProbeDiscoverSymlinkFilesAndNonNil`
- [x] 1.4 `cmd/fibe`: строка `allow_shell без скилла в ~/.claude/skills` для имени, занятого только скиллом репозитория

## 2. Реализация (GREEN)

- [x] 2.1 `Discover`: `ShellAllowed` только при `root.Label == "global"`; `UnknownAllowShell` — имена без выбираемого глобального скилла
- [x] 2.2 Текст предупреждения о заглушке и строки `fibe skills`
- [x] 2.3 DECISIONS.md D-023: закрыть открытый вопрос, уточнить решение 10
- [x] 2.4 `go build ./... && go vet ./... && go test -count=1 ./...` зелёные
