# Design

## Context

Мотивация и границы описаны в `proposal.md`. Текущая реализация `internal/core/run/run.go` останавливается после `repair(1)` со статусом `NEEDS_HUMAN`.

## Goals / Non-Goals

**Goals:**
- Замкнуть цепочку восстановления `best_of_n → repair(1) → escalate(1) → NEEDS_HUMAN` в `--balanced` и `--quality`.
- Соблюдать жёсткий потолок `MaxPaidCalls` и инвариант «не более 1 эскалации на задачу».
- Обеспечить обратную симметрию `Cross-Family Rule`: когда код написал `claude`, его бесплатно ревьюит активная локальная модель (`qwen`/`inkling`) в `ModeReadOnly` без права `veto`.

**Non-Goals:**
- Реализация `test_author`, `planner` или SQLite-журнала.

## Decisions

1. **Поля `RunSpec` и `RunReport` (`internal/core/run/run.go`):**
   - `RunSpec.MaxPaidCalls int`: если `<= 0`, выставляется дефолт по ползунку (`cheap: 0`, `balanced: 4`, `quality: 7`).
   - `RunReport.Escalated bool`, `RunReport.Escalation *swarm.CandidateResult`, `RunReport.AuthorFamily string`, `RunReport.AdvisoryCritic string`.
2. **Метод `Runner.RunEscalate(ctx, EscalateOptions) (CandidateResult, error)` в `internal/core/swarm`:**
   - Запускается в чистом `worktree` от `FrozenBase` (без наложения сломанного локального патча — платная модель чинит с чистого листа, но получает в промпте сводку предыдущих отказов `Feedback`), проверяет `gate.VerifyManifest` и `gate.Run`.
3. **Кросс-критик-консультант:**
   - Если `swarm.ValidateCrossFamily(paidProf.Family, localProf.Family, "advisory_critic") == nil`, в `run.go` создаётся базовый `worktree` и вызывается `e.exec.Run` с `Profile: localProf`, `Mode: executor.ModeReadOnly` и диффом эскалированного патча; результат (`ResultText`) сохраняется в `report.AdvisoryCritic` и файл `advisory_critic.txt` в `RunDir`. Ошибка локального критика не валит зелёную эскалацию.
4. **Заполнение `AuthorFamily`:**
   - Всегда фиксирует `winner.Family` (для локального победителя — `qwen`/`inkling`, для эскалированного или `--quality` платного победителя — `claude`).

## Risks / Trade-offs

- [Риск: локальный критик-консультант упал по таймауту] → Так как критик консультативный (без `veto`), ошибка логируется в `AdvisoryCritic` как предупреждение, а зелёная ветка `READY_FOR_REVIEW` сохраняется.
