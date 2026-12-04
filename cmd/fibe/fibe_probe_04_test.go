package main

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

func TestProbeSelectHintAndExitCodes(t *testing.T) {
	for _, st := range []run.Status{run.StatusNeedsHuman, run.StatusReadyForReviewUnjudged, run.StatusReadyForReview} {
		if h := selectHint(&run.RunReport{TaskID: "x", Status: st, JudgeUnavailable: "stale"}); h != "" {
			t.Fatalf("для %s подсказка пуста, получили %q", st, h)
		}
	}
	if exitCodeFor(run.StatusNeedsHuman) != 1 || exitCodeFor(run.StatusJudgeUnavailable) != 3 ||
		exitCodeFor(run.StatusReadyForReview) != 0 || exitCodeFor(run.StatusReadyForReviewUnjudged) != 0 {
		t.Fatalf("неверные коды выхода")
	}
}
