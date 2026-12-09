package bench

import (
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Зонд: PaidPick без вердикта судьи и с «winner» — судья не принимал, вердикт пуст или all_incomplete.
func TestProbeNewTaskResultPaidPickNoJudge(t *testing.T) {
	cands := []swarm.CandidateResult{
		bmetCand(1, config.LaneFree, false, "", time.Second),
		bmetCand(2, config.LanePaid, true, "", time.Second),
	}
	judges := []*selector.JudgeVerdict{nil, {Verdict: "winner", WinnerIndex: 2}}
	for _, j := range judges {
		for pick, want := range map[run.PaidPick]string{run.PaidPickNoGreen: "", run.PaidPickJudgeRejected: "all_incomplete"} {
			rep := &run.RunReport{Status: run.StatusReadyForReview, Candidates: cands, Judge: j, WinnerIndex: 2, PaidPick: pick}
			if tr := NewTaskResult("t", rep, nil); tr.JudgeVerdict != want || tr.JudgeAccepted {
				t.Errorf("%s judge=%v: %q %v", pick, j, tr.JudgeVerdict, tr.JudgeAccepted)
			}
		}
	}
}
