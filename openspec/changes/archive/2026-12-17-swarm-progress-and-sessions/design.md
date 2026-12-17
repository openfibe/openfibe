# Design

## 1. Заметки о ходе (`internal/core/chat`)

- `swarmJob` получает состояние заметок: начатые и законченные кандидаты шага `swarm` (`candidate_start`/`candidate_done`, пока текущий шаг — `swarm`), флаги `allFailedNoted` и `repairNoted`.
- `onRunEvent` на `stage_start` следующего за `swarm` шага: если все начатые кандидаты закончились и ни один не зелёный (`GatePassed && DQ == ""`), строится строка «all N candidates failed: 1 surgical timed out; 2 contract gate failed; 3 boundary disqualified (DQ_TEST_TAMPERED)». На `stage_start repair` добавляется «moved to the repair step». Строки одного события склеиваются в одно сообщение `Swarm run <id>: …`.
- Доставка — `notify(run, text)`: если `run.Card != 0` или модель бесплатная, вызывается `s.begin(ctx, session, &Queued{Text})` вне `d.mu` (в горутине, чтобы не держать эмиттер прогона). Иначе ничего.
- Итог: в `deliver` условие «платная — выход» сменяется на «платная и `Card == 0` — выход».

## 2. Срок `repair` (`internal/core/run`, `internal/core/config`)

- `Config.RepairTimeoutMin` (`repair_timeout_min`), проверка `< 0` и слияние слоёв как у `gate_timeout_min`. `DefaultRepairTimeout = 30 * time.Minute`, `ResolveRepairTimeout(d, cfg)`. `RunSpec.RepairTimeout`.
- Шаг: `rctx, cancel := context.WithTimeout(ctx, timeout)`. `RunRepair` и повторный судья идут в горутине. `select` ждёт результата или `rctx.Done()`. На истечении срока при живом `ctx`: `cancel`, ожидание результата не дольше `repairGrace = 30s`, затем отчёт `NEEDS_HUMAN`, `RepairTimedOut = true`, `RepairError = "repair timed out after …"`, `taskDone`, сохранение артефактов, возврат без эскалации.
- Chat: `endRun` при `rep.RepairTimedOut` ставит `RunFailed` и `Error = rep.RepairError`.

## 3. Инструменты (`internal/core/chat`)

- `history.Store.RunByID(ctx, id)` — прогон без диалога. Проверка проекта: `Session(run.SessionID).Repo == текущий repo`, иначе `ErrNotFound`.
- `swarm_status`: ответ JSON (`[]runStatus`) с полями из спеки. Агенты идущего прогона берутся из `RunProgress.Steps`: `candidate_start` даёт `running`, `candidate_done` — `passed` или `failed: <причина>`. Агенты законченного прогона берутся из `runs.Load(repo, TaskID)`. Без отчёта — только поля прогона.
- `list_sessions`: `Store.Sessions(ctx, repo, "")` и `Store.Runs` каждого диалога. В ответ идут активные прогоны.
- `read_session`: `Store.Messages`, только текстовые блоки ролей `user`/`assistant`, пределы из спеки, поле `more`.
- `stop_swarm`: прогон своего диалога в `queued|trying|running`, иначе ошибка. Карточка `history.PendingQuestion` с вопросом «Stop swarm run N?» и вариантами `Stop run N` / `Keep it running` идёт тем же путём, что `ask_user`. Ответ разбирает обработчик: точный первый вариант — `StopSwarm`, результат «stopped». Любой другой ответ — «the user declined: <ответ>». Инструмент ждёт, как `ask_user` (`waits = true`).
- Описания инструментов — по одной-две строки, английский.

## 4. Worktree исполнителя (`internal/core/snapshot`, `internal/core/chat/revert.go`)

- `(*Repo).NestedRoot(p) (root string, worktree bool)`: ближайший предок с `.git`; `worktree` — `.git` обычный файл.
- `change`: для `after.Missed` группировка по корню. Worktree даёт одну строку за ход на корень (ключ `r.missed[root]`), прочее — прежняя строка на путь.

## Тесты

- chat: все кандидаты упали → одно сообщение с причинами (платная модель, прогон оркестратора); повтор событий не даёт второго. Истёкший `repair` в отчёте → `failed` и итог. `swarm_status`, `list_sessions`, `read_session` и проект `/b` не виден. `stop_swarm` с ответом «оставить» не останавливает, с «остановить» — останавливает. Три правки в связанном worktree → одна строка, без «cannot be reverted».
- run: зависший агент `repair` и срок 200 мс → `NEEDS_HUMAN`, `RepairTimedOut`, эскалации нет.
- config: `repair_timeout_min` — слои и отрицательное значение.
