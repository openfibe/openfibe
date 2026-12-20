package chat

import (
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// gui-agents-panel-history, спека chat-sessions «Итог вызовов диалога»:
// сценарии «Две полосы», «Смена модели между ходами», «Откат», «Сорванный
// субагент» и сжатия таблицы design §4.

// Сценарий «Две полосы»: ход Claude с 1 000 и 100 поручил поиск двум субагентам
// (каждый — 5 000 и 200), затем ход локальной модели (300 и 30).
func TestUsageTwoLanes(t *testing.T) {
	t.Parallel()
	turns := []history.Turn{
		{Number: 1, Model: "opus", Paid: true},
		{Number: 2, Model: "local", Paid: false},
	}
	msgs := []history.Message{
		{Turn: 1, Role: "assistant", Model: "opus", InputTokens: 900, CachedTokens: 100, OutputTokens: 100},
		{Turn: 2, Role: "assistant", Model: "local", InputTokens: 250, CachedTokens: 50, OutputTokens: 30},
	}
	agents := []history.Agent{
		{Turn: 1, Model: "local", InputTokens: 5000, OutputTokens: 200},
		{Turn: 1, Model: "local", InputTokens: 5000, OutputTokens: 200},
	}
	u := usageOf(turns, msgs, nil, agents, nil)
	wantPaid := history.Spend{Calls: 1, InputTokens: 1000, OutputTokens: 100}
	wantFree := history.Spend{Calls: 3, InputTokens: 10300, OutputTokens: 430}
	if u.Paid != wantPaid || u.Free != wantFree {
		t.Fatalf("полосы:\n paid %+v (нужно %+v)\n free %+v (нужно %+v)", u.Paid, wantPaid, u.Free, wantFree)
	}
}

// Сценарий «Смена модели между ходами»: ход начат платной моделью, во время хода
// выбрана бесплатная — вызов и токены хода в платной полосе (полосу задаёт ход).
func TestUsageLaneByTurnNotModel(t *testing.T) {
	t.Parallel()
	turns := []history.Turn{{Number: 1, Model: "opus", Paid: true}}
	msgs := []history.Message{
		{Turn: 1, Role: "assistant", Model: "local-free", InputTokens: 10, CachedTokens: 0, OutputTokens: 5},
	}
	u := usageOf(turns, msgs, nil, nil, nil)
	if u.Paid.Calls != 1 || u.Paid.InputTokens != 10 || u.Paid.OutputTokens != 5 || u.Free.Calls != 0 {
		t.Fatalf("полоса хода: paid %+v free %+v", u.Paid, u.Free)
	}
}

// Сценарий «Откат»: откат итог не уменьшает — убранные откатом сообщения входят.
func TestUsageRevertKeepsTotals(t *testing.T) {
	t.Parallel()
	turns := []history.Turn{{Number: 1, Model: "opus", Paid: true}}
	msgs := []history.Message{
		{Turn: 1, Role: "assistant", Model: "opus", InputTokens: 10, OutputTokens: 5},
		{Turn: 1, Role: "assistant", Model: "opus", RevertedBy: 2, InputTokens: 20, OutputTokens: 7},
	}
	u := usageOf(turns, msgs, nil, nil, nil)
	if u.Paid.Calls != 1 || u.Paid.InputTokens != 30 || u.Paid.OutputTokens != 12 {
		t.Fatalf("итог после отката: paid %+v", u.Paid)
	}
}

// Сценарий «Сорванный субагент»: субагент остановлен по сроку, модель успела
// сообщить 300 и 20 — один бесплатный вызов с этими токенами.
func TestUsageStoppedSubagent(t *testing.T) {
	t.Parallel()
	agents := []history.Agent{{Turn: 1, Model: "local", State: history.TurnStopped, InputTokens: 300, OutputTokens: 20}}
	u := usageOf(nil, nil, nil, agents, nil)
	if u.Free.Calls != 1 || u.Free.InputTokens != 300 || u.Free.OutputTokens != 20 {
		t.Fatalf("полоса субагента: free %+v", u.Free)
	}
}

// Таблица design §4: ручное сжатие — вызов, автоматическое — только токены;
// старый ход без модели — бесплатная полоса.
func TestUsageCompactionAndOldTurns(t *testing.T) {
	t.Parallel()
	turns := []history.Turn{{Number: 1, Model: "", Paid: false}}
	comps := []history.Compaction{
		{Model: "opus", Paid: true, Manual: true, InputTokens: 100, OutputTokens: 10},
		{Model: "opus", Paid: true, Manual: false, InputTokens: 200, OutputTokens: 20},
		{Manual: true}, // сжала первая ступень: модель не звали
	}
	u := usageOf(turns, nil, comps, nil, nil)
	if u.Paid.Calls != 1 || u.Paid.InputTokens != 300 || u.Paid.OutputTokens != 30 {
		t.Errorf("сжатия: paid %+v", u.Paid)
	}
	if u.Free.Calls != 1 {
		t.Errorf("старый ход: free %+v", u.Free)
	}
}

// Сценарии «Старый прогон» и «Прогон не начинался» таблицы design §4: начатый
// прогон без счёта даёт платные вызовы и Unrecorded; неначатый — ничего.
func TestUsageRunsWithoutAccounting(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	runs := []history.Run{
		{State: history.RunFinished, PaidCalls: 4, StartedAt: at}, // начатый без счёта
		{State: history.RunRejected, PaidCalls: 9},                // не начинался
		{State: history.RunProposed, PaidCalls: 9},                // предложен, не начинался
		{State: history.RunQueued, PaidCalls: 9},                  // ждёт, не начинался
	}
	u := usageOf(nil, nil, nil, nil, runs)
	if u.Paid.Calls != 4 || u.Unrecorded != 1 {
		t.Fatalf("прогоны без счёта: paid %+v unrecorded %d", u.Paid, u.Unrecorded)
	}
}
