package bench

import (
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// quality-cross-family, круг fix1: платный кандидат роя взят без судьи — вердиктом судьи
// бенч считает только его отказ локальным.
func TestNewTaskResultPaidPick(t *testing.T) {
	for _, tc := range []struct {
		pick    run.PaidPick
		verdict string
	}{
		{run.PaidPickNoGreen, ""},
		{run.PaidPickNotJudged, ""},
		{run.PaidPickJudgeRejected, "all_incomplete"},
	} {
		rep := &run.RunReport{
			Status: run.StatusReadyForReview,
			Candidates: []swarm.CandidateResult{
				bmetCand(1, config.LaneFree, true, "", time.Second),
				bmetCand(2, config.LanePaid, true, "", time.Second),
			},
			Judge:       &selector.JudgeVerdict{Verdict: "winner", WinnerLabel: "P", WinnerIndex: 2},
			WinnerIndex: 2,
			PaidPick:    tc.pick,
		}
		if tr := NewTaskResult("t", rep, nil); tr.JudgeVerdict != tc.verdict || tr.JudgeAccepted {
			t.Errorf("%s: judge_verdict=%q judge_accepted=%v", tc.pick, tr.JudgeVerdict, tr.JudgeAccepted)
		}
	}
}
