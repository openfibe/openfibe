package bench

import (
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-fibe-bench (живая проверка): синтетический вердикт --cheap (unjudged) — не вердикт судьи.

func TestNewTaskResultUnjudgedIsNoVerdict(t *testing.T) {
	rep := &run.RunReport{
		Status:      run.StatusReadyForReviewUnjudged,
		Candidates:  []swarm.CandidateResult{bmetCand(1, config.LaneFree, true, "", time.Second)},
		Judge:       &selector.JudgeVerdict{Verdict: "winner", WinnerIndex: 1, Unjudged: true},
		WinnerIndex: 1,
	}
	tr := NewTaskResult("t", rep, nil)
	if tr.JudgeVerdict != "" || tr.JudgeAccepted {
		t.Fatalf("unjudged засчитан как вердикт судьи: %+v", tr)
	}
	s := Summarize([]TaskResult{tr})
	if s.Judged != 0 || s.JudgeAcceptRate != nil {
		t.Fatalf("сводка без судьи: judged %d, rate %v", s.Judged, s.JudgeAcceptRate)
	}
}
