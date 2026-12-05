# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/proc/natural_exit_test.go`, `internal/core/gitx/worktree_hygiene_test.go`, `internal/core/run/save_error_test.go`, `internal/core/run/select_stale_worktree_test.go`, `internal/core/run/probes_failure_test.go`.

## 1. Результат завершившегося процесса (`proc`)

- [x] 1.1 `proc.Run`: признак «снят по контексту» вместо итоговой проверки `ctx.Err()`, `TimedOut` на истёкшем до запуска сроке (design §1–§2); проверить замороженным `internal/core/proc/natural_exit_test.go` (процесс завершился сам с кодом `0`, срок истёк следом — результат без ошибки и без `TimedOut`; сам завершился с ненулевым кодом, контекст отменён следом — код выхода сохранён, ошибка не отмена; срок истёк до запуска — процесс не запущен, `TimedOut`, `DeadlineExceeded`) и существующими `cancel_test.go`, `fibe_probe_01_test.go` пакета.

## 2. Рабочие копии (`gitx`)

- [x] 2.1 `Repo.wtMu`, `addWorktree`, `removeWorktree`; перевести на них все вызовы `git worktree` в `PrepareFrozenBase`, `CreateWorkspace`, `Workspace.Cleanup`, `CreateResultBranch` (design §3); проверить замороженным `internal/core/gitx/worktree_hygiene_test.go` (оставшаяся регистрация при существующем и при удалённом каталоге — `CreateWorkspace` успешен, копия на запрошенном коммите без файлов прежней; оставшаяся регистрация `<task-id>-result` — `CreateResultBranch` успешен; параллельные `CreateWorkspace` и `Cleanup` — команды `git worktree` не пересекаются, ошибок нет) и `go vet ./internal/core/gitx`.
- [x] 2.2 Убедиться, что `fibe select` после убитого процесса доходит до судьи (изменений в `run` не ожидается); проверить замороженным `internal/core/run/select_stale_worktree_test.go` (зарегистрированная рабочая копия `.fibe/wt/<task-id>-judge` перед `SelectTask` — судья вызван, статус по вердикту).

## 3. Ошибка записи отчёта (`run`)

- [x] 3.1 `saveJoin` и замена всех `_ = saveArtifacts(…)` / `_ = saveSelectArtifacts(…)` в `run.go` и `select.go` (design §4); проверить замороженным `internal/core/run/save_error_test.go` (`JUDGE_UNAVAILABLE` + сбой записи — отчёт со статусом и ошибка сохранения; прерывание + сбой записи — ошибка распознаётся как `context.Canceled` и называет сбой сохранения; сбой сборки ветки + сбой записи — обе ошибки; `fibe select` с некорректным ответом судьи + сбой записи — обе ошибки, статус `NEEDS_HUMAN`; прерванный `fibe select` + сбой записи — ошибка распознаётся как `context.Canceled` и называет сбой сохранения, статус `JUDGE_UNAVAILABLE`; на путях со сбоем записи последним событием приходит `task_done` со статусом отчёта; в исходниках `run.go` и `select.go` нет `_ = saveArtifacts(` и `_ = saveSelectArtifacts(`) и существующими тестами пакета.

## 4. Ошибка обработки зондов (`run`)

- [x] 4.1 `runTask`: любая ошибка шага зондов, кроме прерывания, записывается в `report.ProbesUnavailable`, прогон продолжается судьёй без матрицы (design §5); проверить замороженным `internal/core/run/probes_failure_test.go` (`probe_author` оставил вложенный git-репозиторий без коммитов — статус по вердикту судьи, ветка из одного коммита, `probes_unavailable` заполнен, матрицы нет, `paid_calls = 2`) и существующими `resilience_test.go`, `interrupt_test.go` пакета.

## 5. Контракт и итоговая проверка

- [x] 5.1 Записать в `DECISIONS.md` запись `D-014` и пометки «закрыто в D-014» в follow-up'ах D-011, D-012 и D-013 (design §6); проверить `go build ./... && go vet ./... && go test -count=1 ./...`.

## Workflow follow-up

- Приёмка ветки `fibe/fix-run-hygiene`, ревью двумя моделями, слияние в `main`, пересборка `./fibe`.
- На этом же прогоне — живая проверка `fix-probe-collection`: `probes.file_names` в `report.json` содержит только файлы, созданные `probe_author` в этом прогоне.
- `openspec archive fix-run-hygiene --yes`.
