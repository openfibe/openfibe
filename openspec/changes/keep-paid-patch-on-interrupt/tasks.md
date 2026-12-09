# Tasks

## 1. Оплаченный патч при прерывании

- [ ] 1.1 `swarm.CandidateResult.GateInterrupted` (`json:"gate_interrupted,omitempty"`); `runOne`: дифф платного кандидата на неотменяемом контексте со сроком, признак при прерванном гейте (design §1–§2)
- [ ] 1.2 `RunBestOfN` сохраняет запись с `GateInterrupted` (design §3)
- [ ] 1.3 `runTask`: запись `report.Escalation` при прерывании (design §4)
- [ ] 1.4 `printRunSummary`: `gate=interrupted`, строка с путём патча, текст эскалации без результата (design §5)
- [ ] 1.5 Замороженные тесты зелёные: `internal/core/run/paid_patch_interrupt_test.go`, `cmd/fibe/gate_interrupted_summary_test.go`

## 2. Документы

- [ ] 2.1 README (где искать оплаченный патч прерванного прогона), `DECISIONS.md` D-043
