# Design: quality-cross-family

## Context

`RunTask` (`internal/core/run/run.go`): рой → `selector.Deduplicate(candidates)` → зонды → судья → `repair(1)` → `escalate(1)` → ветка. `SelectTask` (`select.go`) повторяет шаг судьи по сохранённым патчам. В `--quality` `swarm.RunBestOfN` добавляет кандидата с индексом `N+1` и `Lane = paid`; дальше он неотличим от локальных.

## Решения

### 1. Кто попадает к проверяющим

Новая функция в `run.go`:

```go
// localCandidates — кандидаты семейства локального автора: только их код
// вправе проверять платные роли (Cross-Family).
func localCandidates(candidates []swarm.CandidateResult, authorFamily string) []swarm.CandidateResult
```

- Семейства сравнивает `sameFamily(a, b string) bool` — без пробелов по краям и регистра, как `swarm.ValidateCrossFamily`. Полоса (`Lane`) в отборе не участвует.
- `RunTask`: автор — `localProf.Family` (после опроса стенда). `groups := selector.Deduplicate(localCandidates(candidates, localProf.Family))`; отсюда же `greenList` для `ShouldRunProbes`, группы зондов и судьи. `--cheap`: `selector.SelectCheap(candidates)` не трогаем — платных кандидатов там нет.
- `SelectTask`: автор — `report.Stand.Family`, а если стенд его не назвал — семейство первого кандидата отчёта (`report.Candidates[0]`, он всегда локальный). `judgeSet := localCandidates(candidates, authorFamily)` (при `report.Repair != nil` — по-прежнему repair-кандидат). Нет локальных зелёных — прежняя ошибка `no green candidates`.
- `report.Candidates` остаётся полным: платный кандидат, его патч и журнал гейта видны в отчёте.

### 2. Платный кандидат как готовая эскалация

После шага судьи и до `repair(1)`:

```go
if !winnerAccepted(verdict) {
	if paid, ok := greenPaidCandidate(candidates, localProf.Family); ok {
		// причина — до подмены вердикта
		report.PaidPick, summary = paidPick(len(groups), verdict)
		verdict = &selector.JudgeVerdict{
			Verdict:     "winner",
			WinnerLabel: "P",
			WinnerIndex: paid.Index,
			Summary:     summary,
		}
		// report.Judge = verdict; критик-консультант — тот же вызов, что после escalate(1)
	}
}
needRepair := !winnerAccepted(verdict) && (len(groups) == 0 || …)
```

`greenPaidCandidate` — первый кандидат не семейства локального автора с `GatePassed`, пустым `DQ` и непустым патчем. Событие нового шага не вводится. Критик-консультант вызывается с теми же условиями и той же проверкой отмены после него, что и после эскалации; повторяющийся код можно вынести в общую функцию. `report.Escalated` и `report.Escalation` не заполняются. `AuthorFamily` ставит существующая сборка ветки из семейства победителя.

`--cheap` не затронут: платных кандидатов нет, `greenPaidCandidate` вернёт `false`.

Причина — тип `PaidPick string` в пакете `run`, поле `RunReport.PaidPick` (`json:"paid_pick,omitempty"`):

| Константа | Значение | Когда | `Summary` |
|---|---|---|---|
| `PaidPickJudgeRejected` | `judge_rejected` | судья вернул `all_incomplete` | `the judge rejected every local candidate: took the paid candidate that passed the gate` |
| `PaidPickNoGreen` | `no_green` | зелёных локальных нет | `no local candidate passed the gate: took the paid candidate that did` |
| `PaidPickNotJudged` | `not_judged` | судья не вызван: бюджет исчерпан | `paid call budget ran out before the judge: took the paid candidate, green local candidates were not reviewed` |

- `journalEntry`: `JudgeRejectedGreen` истинен и при `rep.PaidPick == PaidPickJudgeRejected` (условие о зелёных кандидатах прежнее).
- `bench.NewTaskResult`: при непустом `rep.PaidPick` `JudgeAccepted = false`, а `JudgeVerdict` — `all_incomplete` для `judge_rejected`, иначе пусто.

### 3. Затравка `repair(1)`

`buildRepairInput(localCandidates(candidates, localProf.Family), verdict)` для `repair`; для `escalate(1)` — прежний вызов со всеми кандидатами: сводка отказов платного кандидата полезна платной же модели, а судья эскалацию не проверяет.

### 4. Тесты (пишет оркестратор, заморожены)

`internal/core/run/quality_cross_family_test.go`, префикс помощников — `qcf`; круг fix1 — `internal/core/run/quality_cross_family_fix1_test.go` и `internal/core/bench/paid_pick_test.go`.

## Risks / Trade-offs

- **Лучший платный патч не выиграет у принятого локального** — решение 1 proposal'а.
- **Вердикт `all_incomplete` заменяется вердиктом `P`** в `report.json` и `judge.json` — так же, как после эскалации; разбор дефектов локальных патчей в артефактах не остаётся.
