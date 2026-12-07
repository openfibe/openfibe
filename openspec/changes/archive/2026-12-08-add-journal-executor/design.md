## Context

- `swarm.runOne` собирает `CandidateResult` из профиля кандидата и `ExecResult`. `Profile.Executor` — `""`, `cli` или `native` (D-030), маршрутизирует `executor.Dispatch`.
- Журнал (`internal/core/store`, D-021): `SchemaVersion = 1`, `migrate` создаёт таблицу `runs` (`schema0DDL`) при версии 0 и ставит `PRAGMA user_version`. `openRO` (для `fibe report`) открывает `mode=ro`, версия 0 — пустой журнал, версия больше известной — ошибка.
- `Stats` группирует строки по `(class, workflow, local_model)`. Потребители: `fibe report` (текст и `--json`), `fibe plan` и `fibe do` (история в промпте планировщика, `planner.go`).

## Goals / Non-Goals

**Goals:** исполнитель кандидата в `report.json`, исполнитель прогона в журнале, ячейки сводки раздельно по исполнителю; миграция без потери строк.

**Non-Goals:**
- колонка скиллов в журнале;
- сам `fibe bench`;
- исполнитель repair и эскалации в строке журнала (они видны у кандидатов в `report.json`).

## Decisions

1. **`swarm.CandidateResult.Executor string`** (`json:"executor"`). В `runOne` — `profile.Executor`, при пустом — `config.ExecutorCLI`. То же у repair и эскалации (общий `runOne`).
2. **Журнал, схема v2:**
   - `SchemaVersion = 2`;
   - `migrate`: при версии 0 — `schema0DDL` и затем шаг v1 → v2; при версии 1 — только шаг v1 → v2;
   - шаг v1 → v2: `ALTER TABLE runs ADD COLUMN executor TEXT NOT NULL DEFAULT 'cli'`;
   - всё в той же транзакции IMMEDIATE, версия ставится в конце.
3. **`Entry.Executor string`** (`json:"executor"`): в `upsertSQL` (вставка и `DO UPDATE SET executor=excluded.executor`), `entryColumns` и `scanEntry`. Пустой `Executor` пишется как `cli`.
4. **Чтение базы v1** (`openRO` вернул версию 1): выборка подставляет `'cli' AS executor` вместо колонки; файл не меняется. `openRO` возвращает версию, `Entries` выбирает список колонок по ней.
5. **`RunReport.LocalExecutor`** (`json:"local_executor,omitempty"`) — исполнитель локального профиля (`localProf.Executor`, пустой — `cli`), ставится при создании отчёта: прогон без кандидатов (провал `test_author`, прерывание) тоже знает исполнителя (ревью `1ed97cf`).
   **`journalEntry`:** `Executor` — `LocalExecutor`, если он не пуст; иначе исполнитель первого кандидата с `Lane == free`, иначе первого кандидата, иначе `cli`; пустой `Executor` кандидата (отчёт до этой версии, `fibe select`) — `cli`.
   Конкурентная миграция уже защищена: транзакция IMMEDIATE и перечитывание версии внутри неё — второй писатель видит версию 2 и `ALTER TABLE` не повторяет.
6. **Ячейка:**
   - `cellKey{class, workflow, model, executor}`, `Cell.Executor` (`json:"executor"`);
   - сортировка после `local_model` — по `executor`.
7. **`fibe report`** (текст): колонка `исполнитель` сразу после `модель`.
8. **Планировщик:** строка истории — `- <class>/<workflow>/<local_model>/<executor>: n=…`.

## Risks / Trade-offs

- **Ячейки истории дробятся по исполнителю**, и до порога достаточности (`journal_min_n`) они доберутся позже. Это и нужно для честного сравнения в `fibe bench`.
- **Старая версия `fibe` на базе v2** получит ошибку «журнал создан более новой версией». Это действующее требование «Версия схемы журнала».
