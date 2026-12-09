package run

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/selector"
)

// Зонд: paidPick — порядок проверок и тексты Summary.
func TestProbePaidPickOrderAndSummary(t *testing.T) {
	rej := &selector.JudgeVerdict{Verdict: "all_incomplete"}
	win := &selector.JudgeVerdict{Verdict: "winner", WinnerIndex: 1}
	const rejected = "the judge rejected every local candidate: took the paid candidate that passed the gate"
	const noGreen = "no local candidate passed the gate: took the paid candidate that did"
	const notJudged = "paid call budget ran out before the judge: took the paid candidate, green local candidates were not reviewed"
	cases := []struct {
		groups  int
		v       *selector.JudgeVerdict
		pick    PaidPick
		summary string
	}{
		{0, rej, PaidPickJudgeRejected, rejected},
		{2, rej, PaidPickJudgeRejected, rejected},
		{0, nil, PaidPickNoGreen, noGreen},
		{0, win, PaidPickNoGreen, noGreen},
		{1, nil, PaidPickNotJudged, notJudged},
		{3, win, PaidPickNotJudged, notJudged},
	}
	for i, c := range cases {
		p, s := paidPick(c.groups, c.v)
		if p != c.pick || s != c.summary {
			t.Errorf("case %d: %q %q", i, p, s)
		}
	}
	if PaidPickNoGreen != "no_green" || PaidPickJudgeRejected != "judge_rejected" || PaidPickNotJudged != "not_judged" {
		t.Fatal("значения констант")
	}
}
