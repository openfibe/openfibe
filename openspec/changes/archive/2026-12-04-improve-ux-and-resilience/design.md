# Design

## Context

Мотивация — `proposal.md` и `D-010`. Текущее состояние:

- `run.Engine.RunTask` (`internal/core/run/run.go`) — единственный фасад прогона; ничего не сообщает до возврата `RunReport`.
- `selector.Judge` и `selector.RunBlindProbes` вызывают `exec.Run` и сразу разбирают `StructuredOutput`/`ResultText`. `executor.ExecResult` уже несёт `IsError` и `TimedOut` (из конверта `claude -p --output-format json`), но никто их не смотрит — отсюда `invalid character 'Y'` на тексте `You've hit your weekly limit`.
- Любая ошибка судьи или зондов в `RunTask` — немедленный `return report, err`.
- Коммит `frozenBase` создаётся в `gitx.PrepareFrozenBase` и нигде не сохраняется; текст задачи на диск не пишется; поле `Patch` у `CandidateResult` — `json:"-"`, патчи лежат только в `c<N>.patch`.

## Goals / Non-Goals

**Goals:**
- Прогресс — типизированные события ядра, рендер — только в `cmd/fibe`.
- Отказ платного агента на шагах выбора — штатный исход, а не ошибка разбора.
- Повторный выбор без GPU по артефактам прогона.

**Non-Goals:**
- Повторный прогон зондов в `fibe select` (файлы зондов не сохраняются; ветка из `fibe select` собирается без коммита зондов).
- Распознавание отказа платного агента в `escalate(1)` и в `+1` платном кандидате `--quality` — там отказ и так даёт красный гейт и штатный `NEEDS_HUMAN`.
- Закрепление `frozenBase` отдельной ссылкой git (см. риски).
- Классификация причин отказа (лимит / авторизация / сеть) — хранится текст как есть.

## Decisions

1. **События — `run.Event` и колбэк `RunSpec.OnEvent func(Event)`.**
   ```go
   type EventKind string // stage_start | candidate_start | candidate_done | task_done
   type Stage string     // preflight | swarm | probes | judge | repair | escalate | branch
   type Event struct {
       Time      time.Time
       TaskID    string
       Kind      EventKind
       Stage     Stage                  // для stage_start
       Index     int                    // для candidate_*
       Lens      swarm.Lens             // для candidate_*
       Candidate *swarm.CandidateResult // для candidate_done
       Status    Status                 // для task_done
       Reason    string                 // для task_done: причина JUDGE_UNAVAILABLE / ошибки
   }
   ```
   Время и `TaskID` проставляет внутренний эмиттер; он же держит мьютекс, поэтому вызовы колбэка последовательны, а `nil`-колбэк — no-op. Почему не канал: канал требует от CLI отдельной горутины и протокола закрытия, колбэк проще и тестируется синхронно. Почему не `io.Writer` с текстом: AGENTS.md требует типизированных структур из ядра.
   `task_done` эмитится на каждом возврате `RunTask` после создания отчёта (в том числе на ошибке — со `Status` отчёта и `Reason` = текст ошибки).

2. **Хуки кандидатов в `swarm`.** `BestOfNOptions` получает `OnCandidateStart func(index int, lens Lens)` (после захвата слота семафора, т.е. когда кандидат реально стартует) и `OnCandidateDone func(CandidateResult)` (после `runOne`, в том числе при ошибке — с тем, что есть). `swarm` не знает про `run.Event` — зависимость не разворачивается. Для `repair(1)` и `escalate(1)` событие `candidate_done` эмитит сам `run` после вызова.

3. **Отказ агента — `selector.ErrAgentUnavailable`.** Сентинел-ошибка; `Judge` и `RunBlindProbes` сразу после `exec.Run` проверяют `res.IsError || res.TimedOut` и возвращают `fmt.Errorf("судья недоступен: %w: %s", ErrAgentUnavailable, причина)`, где причина — обрезанный `ResultText` (или «таймаут»). Разбор JSON до этого не доходит. Ответ без `IsError`, который не разбирается, — по-прежнему обычная ошибка (сценарий «некорректный ответ доступного судьи»). Почему не отдельный статус в `JudgeVerdict`: вердикта нет, а `errors.Is` даёт вызывающему ровно один признак без новых полей в типах селектора.

4. **Реакция `run`.**
   - Зонды: `errors.Is(err, ErrAgentUnavailable)` → `report.ProbesUnavailable = err.Error()`, `probes = nil`, идём к судье.
   - Судья (основной и для repair-кандидата): → `report.Status = JUDGE_UNAVAILABLE`, `report.JudgeUnavailable = err.Error()`, сохранить артефакты, `task_done`, `return report, nil`. `repair(1)`/эскалация не запускаются.
   - Платный вызов со отказом считается в `PaidCalls` (консервативно: таймаут мог стоить денег, а различать «оплачен/не оплачен» по ответу CLI ненадёжно).

5. **Новые поля `RunReport`:** `BaseSHA` (`base_sha`), `FrozenSHA` (`frozen_sha`), `MaxPaidCalls` (`max_paid_calls`), `JudgeUnavailable` (`judge_unavailable,omitempty`), `ProbesUnavailable` (`probes_unavailable,omitempty`). Новый статус `StatusJudgeUnavailable = "JUDGE_UNAVAILABLE"`. `task.md` пишется в `RunDir` сразу после создания отчёта (после предполётной проверки), до роя — чтобы пережить падение посреди прогона.

6. **`Engine.SelectTask(ctx, SelectSpec) (*RunReport, error)`.**
   ```go
   type SelectSpec struct {
       RepoRoot     string
       TaskID       string
       TaskPrompt   string        // переопределение (--spec); пусто — task.md из RunDir
       AgentTimeout time.Duration
       Config       *config.Config
       OnEvent      func(Event)
   }
   ```
   Порядок проверок до вызова судьи (каждая — ошибка без платного вызова): `report.json` читается и разбирается; `Status == JUDGE_UNAVAILABLE` (иначе ошибка с фактическим статусом — `fibe select` не перевешивает вынесенный `all_incomplete` и не пересобирает готовую ветку); `refs/heads/fibe/<id>` нет; `BaseSHA`/`FrozenSHA` заданы и коммит `FrozenSHA` существует; текст задачи есть; `PaidCalls < MaxPaidCalls` отчёта (потолок не повышается — D-009 без исключений); при `report.Repair != nil` repair-кандидат зелёный, не дисквалифицирован и `repair1.patch` читается; `Cross-Family` (`swarm.ValidateCrossFamily(автор, платный профиль, "judge")`); есть зелёные недисквалифицированные кандидаты.
   В набор берутся только кандидаты, на которые ссылается текущий `report.json`: патчи подгружаются в `Candidates[i].Patch` из `c<Index>.patch` (и `GateOutput` из `c<Index>.gate.log`), `repair1.patch` → `Repair` — только если `report.Repair != nil` (устаревший файл от прошлого прогона с тем же id не подхватывается). Эскалации при `JUDGE_UNAVAILABLE` не бывает. Набор для судьи: если `report.Repair != nil`, — **только repair-кандидат** (как в `RunTask`: repair существует лишь после `all_incomplete` или 0 зелёных, и повторный судья не должен перевешивать уже вынесенный `all_incomplete` по кандидатам роя); иначе — `Deduplicate(candidates)`. Семейство автора для `Cross-Family` — `report.Stand.Family`, при пустом — семейство первого кандидата бесплатной полосы. Платный профиль — `resolveProfiles(cfg, SliderBalanced)`.
   Исходы: `winner` → `CreateResultBranch` (без зондов), `READY_FOR_REVIEW`, `WinnerIndex`, `AuthorFamily`; `all_incomplete` → `NEEDS_HUMAN`; отказ → `JUDGE_UNAVAILABLE`. Если судья ответил, а довести выбор не удалось (ответ не разбирается или содержит неизвестную метку/вердикт — ошибка `selector.Judge` без `ErrAgentUnavailable`, победитель не найден, сборка ветки упала), — статус `NEEDS_HUMAN`, `judge_unavailable` пуст, текст ошибки в `error`, `SelectTask` возвращает ошибку: оплаченный ответ судьи не должен вести к повторным платным `fibe select`. При `report.Repair != nil`, если repair не зелёный или `repair1.patch` не читается, — ошибка с упоминанием `repair` до вызова судьи. Во всех исходах `PaidCalls++`, `JudgeUnavailable` перезаписывается (очищается при ответе судьи). `SelectTask` пишет **только** `report.json` и `judge.json` (не через `saveArtifacts`): `c*.patch`, `c*.gate.log`, `repair1.*`, `c*.raw.json` и `task.md` не трогаются ни при каком исходе, в том числе если какой-то патч не прочитался. Каталог записи — тот, из которого прочитан отчёт (`<RepoRoot>/.fibe/runs/<id>`): `report.RunDir` перезаписывается им сразу после разбора, иначе после переноса репозитория отчёт уходил бы по старому пути, а потолок `MaxPaidCalls` обходился. Данные исходного прогона сохраняются: матрица зондов `probes` и `wall_sec` не меняются.
   Эмитит `stage_start(judge)`, `stage_start(branch)` при победителе, `task_done`.

7. **CLI.** `fibe run` всегда передаёт `OnEvent`, печатающий `formatEvent(ev)` в `stderr`. `formatEvent` — чистая функция `run.Event → string`, строка начинается с `[ЧЧ:ММ:СС]` (локальное время), итог кандидата — `c<N> [<lens>] gate=green|red dq=… <длительность>` с длительностью `Duration.Round(time.Second)`. Коды — чистая функция `exitCodeFor(run.Status) int` (`0/0/1/3`); ошибка выполнения — `1`. Подкоманда `fibe select [флаги] <task-id>` (позиционный аргумент после флагов, либо `--id`), флаги `--repo`, `--spec`, `--timeout`, `--json`; тот же рендер прогресса, та же итоговая сводка `printRunSummary`. При `JUDGE_UNAVAILABLE` в `stderr` печатается результат чистой функции `selectHint(*run.RunReport) string` — причина отказа и строка `fibe select <task-id>` (для остальных статусов — пустая строка). Строка итога кандидата с красным гейтом содержит `gate=red` и причину дисквалификации, если она есть.

## Risks / Trade-offs

- [Два одновременных `fibe select` по одному id оба проходят проверку бюджета] → команду запускает человек, блокировка не вводится; при автоматизации — файл-замок в каталоге прогона.
- [Ненулевой код выхода `claude` без JSON-конверта (сеть, авторизация) по-прежнему даёт ошибку разбора, а не `JUDGE_UNAVAILABLE`] → вне объёма change'а: классификация таких отказов — отдельным change'ем.

- [Коммит `frozenBase` не закреплён ссылкой и через ~2 недели может быть удалён `git gc`] → `fibe select` проверяет существование коммита и честно отказывает; закрепление `refs/fibe/…` — отдельным change'ем, если понадобится.
- [Отказы считаются в `PaidCalls`, повторные `fibe select` при лимите выбирают бюджет (в `--balanced` после отказа зондов и судьи остаётся 2 попытки)] → потолок не повышается намеренно (D-009); при исчерпании человек перезапускает `fibe run` или выбирает вручную по `c*.patch`.
- [Колбэк `OnEvent` с медленным выводом тормозит рой] → вызовы короткие (одна строка в `stderr`); при необходимости CLI сам буферизует.
- [Таймаут судьи теперь `JUDGE_UNAVAILABLE`, а не ошибка] → это и нужно: зелёные патчи сохранены, выбор допрогоняется `fibe select`.

## Migration Plan

Обратно совместимо: новые поля отчёта, новый статус, новая подкоманда. Старые `report.json` без `frozen_sha` для `fibe select` не годятся — команда отказывает с причиной.
