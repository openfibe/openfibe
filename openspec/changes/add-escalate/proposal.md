# Proposal

## Why

В `bootstrap-v1a-core` реализован локальный дожим `repair(1)`, но при его провале в дефолтном `--balanced` задача сразу завершается со статусом `NEEDS_HUMAN`. По дизайну v2 (§5.5, §5.8) и решению `D-006` в `--balanced` и `--quality` после провала `repair(1)` должна срабатывать ровно одна эскалация на платную модель (`Sonnet`) в рамках жёсткой квоты платных вызовов, с бесплатным локальным кросс-семейным критиком-консультантом (без `veto`) и явной меткой `author_family` в отчёте.

## What Changes

- Добавляется переход `escalate(1)` в `internal/core/swarm` и `internal/core/run`: если локальный рой и `repair(1)` не довели задачу до принятого решения, в `--balanced` / `--quality` запускается ровно одна попытка на платном профиле (`paidProf`) в чистом `worktree` от `frozenBase` со сводкой предыдущих ошибок и строгой проверкой `Hash Lock` + гейта.
- Добавляется бесплатный кросс-семейный критик-консультант (`AdvisoryCritic`) на активной локальной модели (`ModeReadOnly`, без права `veto`, с проверкой `Cross-Family Rule`) для эскалированного патча.
- В `RunSpec` и `RunReport` добавляются жёсткий потолок `MaxPaidCalls` (дефолты: `0` для `--cheap`, `4` для `--balanced`, `7` для `--quality`), флаг `Escalated`, поле `AuthorFamily` (семейство автора победившего решения) и `AdvisoryCritic`.
- Гарантируется инвариант: не более 1 эскалации на задачу; при провале эскалации или исчерпании `MaxPaidCalls` задача завершается со статусом `NEEDS_HUMAN`.

## Capabilities

### New Capabilities

### Modified Capabilities
- `swarm-execution`: Добавляется требование платной эскалации `escalate(1)` после провала `repair(1)`, потолка `paid_calls_budget` и бесплатного локального кросс-критика-консультанта без `veto`.

## Impact

- Затронутые пакеты: `internal/core/swarm`, `internal/core/run`, `cmd/fibe` (вывод `AuthorFamily` / `Escalated` / `AdvisoryCritic` в отчёте).
- Первый change, реализуемый через dogfooding самим `./fibe run` поверх `3 × Qwen 4 35B-A3B + Sonnet judge`.
