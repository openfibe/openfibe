# Design: quality-cross-family

## Context

`RunTask` (`internal/core/run/run.go`): рой → `selector.Deduplicate(candidates)` → зонды → судья → `repair(1)` → `escalate(1)` → ветка. `SelectTask` (`select.go`) повторяет шаг судьи по сохранённым патчам. В `--quality` `swarm.RunBestOfN` добавляет кандидата с индексом `N+1` и `Lane = paid`; дальше он неотличим от локальных.

## Решения

### 1. Кто попадает к проверяющим

Новая функция в `run.go`:

```go
// localCandidates — кандидаты, чей код вправе проверять платные роли
// (Cross-Family): без кандидата платной полосы.
func localCandidates(candidates []swarm.CandidateResult) []swarm.CandidateResult
```

- `RunTask`: `groups := selector.Deduplicate(localCandidates(candidates))`; отсюда же `greenList` для `ShouldRunProbes`, группы зондов и судьи. `--cheap`: `selector.SelectCheap(candidates)` не трогаем — платных кандидатов там нет.
- `SelectTask`: `judgeSet := localCandidates(candidates)` (при `report.Repair != nil` — по-прежнему repair-кандидат). Нет локальных зелёных — прежняя ошибка `no green candidates`.
- `report.Candidates` остаётся полным: платный кандидат, его патч и журнал гейта видны в отчёте.

### 2. Платный кандидат как готовая эскалация

После шага судьи и до `repair(1)`:

```go
if !winnerAccepted(verdict) {
	if paid, ok := greenPaidCandidate(candidates); ok {
		verdict = &selector.JudgeVerdict{
			Verdict:     "winner",
			WinnerLabel: "P",
			WinnerIndex: paid.Index,
			Summary:     "no local candidate was accepted: the paid candidate passed the gate",
		}
		// report.Judge = verdict; критик-консультант — тот же вызов, что после escalate(1)
	}
}
needRepair := !winnerAccepted(verdict) && (len(groups) == 0 || …)
```

`greenPaidCandidate` — первый кандидат с `Lane == config.LanePaid`, `GatePassed`, пустым `DQ` и непустым патчем. Событие нового шага не вводится. Критик-консультант вызывается с теми же условиями и той же проверкой отмены после него, что и после эскалации; повторяющийся код можно вынести в общую функцию. `report.Escalated` и `report.Escalation` не заполняются. `AuthorFamily` ставит существующая сборка ветки из семейства победителя.

`--cheap` не затронут: платных кандидатов нет, `greenPaidCandidate` вернёт `false`.

### 3. Затравка `repair(1)`

`buildRepairInput(localCandidates(candidates), verdict)` для `repair`; для `escalate(1)` — прежний вызов со всеми кандидатами: сводка отказов платного кандидата полезна платной же модели, а судья эскалацию не проверяет.

### 4. Тесты (пишет оркестратор, заморожены)

`internal/core/run/quality_cross_family_test.go`, префикс помощников — `qcf`.

## Risks / Trade-offs

- **Лучший платный патч не выиграет у принятого локального** — решение 1 proposal'а.
- **Вердикт `all_incomplete` заменяется вердиктом `P`** в `report.json` и `judge.json` — так же, как после эскалации; разбор дефектов локальных патчей в артефактах не остаётся.
