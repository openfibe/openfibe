package executor

// Правки по ревью complete-token-accounting: все причины неполноты попытки
// видны, расхождение итога CLI не затирает исходную причину; повтор снимка
// одного ответа не удваивает расход.

import "testing"

func TestAllAttemptReasonsKept(t *testing.T) {
	l := NewAttemptLedger()
	a := l.Plan("candidate-1", "candidate", "m", BandPaid)
	l.ConfirmSent(a)
	l.Observe(a, Observation{Reply: "r1", EventID: "r1", Inexact: true, Usage: UsageFields{InputTokens: intptr(9), OutputTokens: intptr(2)}})
	l.Observe(a, Observation{EventID: "final", Summary: true, Semantics: UsageSnapshot, Usage: UsageFields{InputTokens: intptr(5)}})
	l.NoteGap(a, GapAPIError)
	l.NoteGap(a, GapStreamBroken)
	l.Finish(a)
	p := l.Project()
	for _, g := range []Gap{GapAPIError, GapStreamBroken, "overlap"} {
		if p.Gaps[g] != 1 || p.Partial[g] != 1 {
			t.Errorf("причина %q: gaps %v, partial %v", g, p.Gaps, p.Partial)
		}
	}
	if p.TotalInputTokens != 9 {
		t.Errorf("вход %d, нужно 9", p.TotalInputTokens)
	}
}

func TestRepeatedReplySnapshotCountedOnce(t *testing.T) {
	l := NewAttemptLedger()
	a := l.Plan("summary-1", "compaction", "m", BandPaid)
	l.ConfirmSent(a)
	for i, in := range []int{80, 84} {
		l.Observe(a, Observation{Reply: "item", EventID: string(rune('a' + i)), Version: i + 1, Semantics: UsageSnapshot, Inexact: true,
			Usage: UsageFields{InputTokens: intptr(in), OutputTokens: intptr(1)}})
	}
	l.Finish(a)
	if p := l.Project(); p.Calls != 1 || p.TotalInputTokens != 84 || p.OutputTokens != 1 {
		t.Errorf("проекция: %+v", p)
	}
}
