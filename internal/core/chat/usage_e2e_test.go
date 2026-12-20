package chat_test

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// Два Last, один инструмент и заведомо чужой накопленный итог Codex.
func TestAccountingEndToEnd(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Text: "Reading.", Calls: []codextest.AppCall{cxCall("call_1", "read_file", `{"path":"a.txt"}`)}, Direct: true}, codextest.Reply{Text: "Done."}),
	}}, fakeScript{}, nil)
	c.write("a.txt", "alpha")
	if got := rvtTurn(c.chtEnv, c.id, 1, "go", 0); got.State != history.TurnDone {
		t.Fatal(got)
	}
	c.wait(c.id, 1, "usage", func(e chat.Event) bool {
		return e.Accounting != nil && e.Seq == e.Accounting.Version && e.Accounting.Total.TotalInputTokens == 84000
	})
	for range 2 {
		st := c.open(c.id)
		a := st.Accounting
		if a == nil || a.Version != st.Seq || a.Turns != 1 || a.Total.Calls != 2 || a.Total.Tools != 1 || a.Total.CountersExact || a.Total.Limitations[executor.GapOpaqueCLI] != 1 {
			t.Fatalf("%+v", a)
		}
		for _, p := range []executor.UsageProjection{a.Total, a.Bands[executor.BandPaid], a.Models["gpt"], a.Groups[0].UsageProjection} {
			if p.TotalInputTokens != 168000 || p.OutputTokens != 2000 || p.CacheReadInputTokens != 160000 || p.OrdinaryInputTokens != 8000 {
				t.Fatal(p)
			}
		}
		if st.Usage.Paid.Calls != 1 {
			t.Fatal(st.Usage)
		}
		c.restart()
	}
}

// Нет ответа с расходом: после перезапуска остаётся причина пропуска.
func TestAccountingFailureEndToEnd(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("done")}}}, nil)
	if got := rvtTurn(c.chtEnv, c.id, 1, "ok", 0); got.State != history.TurnDone {
		t.Fatal(got)
	}
	st := c.open(c.id)
	if st.Accounting.Total.TotalInputTokens != 123 || st.Accounting.Total.OutputTokens != 9 {
		t.Fatal(st.Accounting)
	}
	err := c.store.SaveAttempt(context.Background(), c.id, history.AttemptRecord{Key: "failed", Owner: "turn-1", Role: "orchestrator", Band: "paid", Model: "opus", State: "sent"})
	if err != nil {
		t.Fatal(err)
	}
	c.restart()
	st = c.open(c.id)
	p := st.Accounting.Total
	if p.TotalInputTokens != 123 || p.OutputTokens != 9 || p.Completeness != executor.CompletenessPartial || p.CallsWithoutUsage != 1 || p.Missing[executor.GapInterrupted] != 1 || p.Gaps[executor.GapInterrupted] != 1 {
		t.Fatal(p)
	}
}
