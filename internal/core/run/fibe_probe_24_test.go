package run

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Зонд: journalEntry — JudgeRejectedGreen от paid_pick только при зелёных кандидатах.
func TestProbeJournalPaidPickRejected(t *testing.T) {
	green := swarm.CandidateResult{Index: 1, Lane: config.LaneFree, Family: "qwen", GatePassed: true}
	red := swarm.CandidateResult{Index: 2, Lane: config.LaneFree, Family: "qwen"}
	cases := []struct {
		name  string
		cands []swarm.CandidateResult
		pick  PaidPick
		want  bool
	}{
		{"rejected green", []swarm.CandidateResult{green}, PaidPickJudgeRejected, true},
		{"rejected none green", []swarm.CandidateResult{red}, PaidPickJudgeRejected, false},
		{"no_green", []swarm.CandidateResult{red}, PaidPickNoGreen, false},
		{"not_judged", []swarm.CandidateResult{green}, PaidPickNotJudged, false},
		{"empty", []swarm.CandidateResult{green}, "", false},
	}
	for _, c := range cases {
		e := journalEntry(&RunReport{Candidates: c.cands, PaidPick: c.pick}, "/r")
		if e.JudgeRejectedGreen != c.want {
			t.Errorf("%s: %v", c.name, e.JudgeRejectedGreen)
		}
	}
}

// Зонд: поле paid_pick в JSON отчёта — omitempty.
func TestProbePaidPickJSON(t *testing.T) {
	b, _ := json.Marshal(RunReport{})
	if strings.Contains(string(b), "paid_pick") {
		t.Fatalf("пустое поле не опускается: %s", b)
	}
	b, _ = json.Marshal(RunReport{PaidPick: PaidPickNotJudged})
	if !strings.Contains(string(b), `"paid_pick":"not_judged"`) {
		t.Fatalf("%s", b)
	}
}
