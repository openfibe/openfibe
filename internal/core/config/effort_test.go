package config

import (
	"strings"
	"testing"
)

func TestEffortValidation(t *testing.T) {
	for _, entry := range []string{"judge: huge", "unknown: low", "orchestrator: low", "candidate: high", "reviewer/claude-opus: low", "paid_candidate: high"} {
		_, err := modesLoad(t, "modes:\n  balanced:\n    effort: {"+entry+"}\n")
		if err == nil || !strings.Contains(err.Error(), "modes.balanced.effort.") {
			t.Errorf("%s: %v", entry, err)
		}
	}
	cfg, err := modesLoad(t, "modes:\n  quality:\n    reviewers: [claude-opus]\n    effort: {judge: high, planner: low, reviewer/claude-opus: max}\n")
	if err != nil {
		t.Fatal(err)
	}
	m := modeOf(t, cfg, ModeQuality)
	delete(m.Effort, "judge")
	if modeOf(t, cfg, ModeQuality).Effort["judge"] != "high" {
		t.Fatal("общая карта")
	}
}
