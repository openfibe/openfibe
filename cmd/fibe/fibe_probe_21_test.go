package main

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Проба: эскалация без записи — новый текст, старый не печатается, строк «kept» нет.
func TestProbe21EscalationNoRecord(t *testing.T) {
	rep := &run.RunReport{
		TaskID: "x", RunDir: "d", Escalated: true,
		Candidates: []swarm.CandidateResult{{Index: 1}},
	}
	out := captureSummary(t, func() { printRunSummary(rep) })
	if !strings.Contains(out, "  escalate(1): no result (paid call counted)") {
		t.Fatalf("нет нового текста:\n%s", out)
	}
	if strings.Contains(out, "budget exhausted") || strings.Contains(out, "paid patch kept") {
		t.Fatalf("лишние строки:\n%s", out)
	}
}
