package bench

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

func TestEffortDifference(t *testing.T) {
	a := &config.Mode{Effort: map[string]string{"judge": "high", "test_author": "low", "reviewer/x": "high"}}
	if got := modeWarnings(a, &config.Mode{}); len(got) != 1 {
		t.Fatal(got)
	}
}
