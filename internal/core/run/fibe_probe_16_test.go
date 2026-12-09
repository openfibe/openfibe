package run_test

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Зонд: ErrArtifactMismatch и PlanTask с пустым текстом — английские тексты.
func TestProbeSentinelAndPlanEmptyEnglish(t *testing.T) {
	if got := run.ErrArtifactMismatch.Error(); got != "run directory file does not match report.json" {
		t.Fatalf("ErrArtifactMismatch = %q", got)
	}
	e := run.NewEngine(nil, nil)
	_, err := e.PlanTask(context.Background(), run.PlanSpec{Request: "   "})
	if err == nil || err.Error() != "task text is empty" {
		t.Fatalf("PlanTask err = %v", err)
	}
}
