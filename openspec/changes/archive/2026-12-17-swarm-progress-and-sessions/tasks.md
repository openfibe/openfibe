# Tasks

## 1. Срок repair
- [x] 1.1 `config`: ключ `repair_timeout_min` (проверка, слои), тесты
- [x] 1.2 `run`: `DefaultRepairTimeout`, `ResolveRepairTimeout`, `RunSpec.RepairTimeout`, срок шага с ожиданием 30 с, поле отчёта `repair_timed_out`, тест зависшего дожима
- [x] 1.3 `chat`: `endRun` даёт `failed` по `RepairTimedOut`, тест

## 2. Заметки о ходе
- [x] 2.1 `chat`: учёт кандидатов шага swarm, заметки «all candidates failed» и «repair», склейка, без повторов
- [x] 2.2 `chat`: доставка заметок и итога прогону оркестратора у платной модели, тесты

## 3. Инструменты
- [x] 3.1 `history`: `RunByID`, тест
- [x] 3.2 `chat`: `swarm_status`, тест (свой, чужой проект)
- [x] 3.3 `chat`: `list_sessions`, `read_session` с пределами, тесты
- [x] 3.4 `chat`: `stop_swarm` через карточку вопроса, тесты (отказ, согласие, чужой диалог)

## 4. Worktree исполнителя
- [x] 4.1 `snapshot`: `NestedRoot`, тест
- [x] 4.2 `chat/revert.go`: одна строка на worktree за ход, тест

## 5. Инцидент 2026-12-17
- [x] 5.1 `chat`: причина отмены прогона (`context.Cause`) в `Run.Error`, тест
- [x] 5.2 `swarm`: строка `gate timed out after …` в логе гейта кандидата, тест
- [x] 5.3 `chat`: повтор без рассуждений после отказа `Invalid signature in thinking block`, граница в памяти диалога, тесты
- [x] 5.4 `gui`: причина сбоя хода в ленте, строке панели и уведомлении, тесты
- [x] 5.5 `config`/`chat`: ключ `agent_timeout_min`, тесты
- [x] 5.6 `gui`: кнопка «Start swarm» у ждущего прогона на панели агентов, тесты

## 6. Проверки
- [x] 6.1 `go build ./... && go vet ./... && go test -count=1 ./...`
- [x] 6.2 `scripts/check-gui.sh` (изменения в `gui/`)
