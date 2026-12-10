package main

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Замороженный тест change'а untrusted-repo-edges: сценарий «Все отвергнуты
// из-за фильтра git», строка сводки.
func TestSummaryNamesSkippedEscalation(t *testing.T) {
	rep := &run.RunReport{TaskID: "x", Status: run.StatusNeedsHuman, EscalationSkipped: "причина пропуска"}
	if out := captureSummary(t, func() { printRunSummary(rep) }); !strings.Contains(out, "escalate(1): skipped: причина пропуска") {
		t.Errorf("в сводке нет причины пропуска:\n%s", out)
	}
	rep.EscalationSkipped = ""
	if out := captureSummary(t, func() { printRunSummary(rep) }); strings.Contains(out, "escalate(1)") {
		t.Errorf("лишняя строка об эскалации:\n%s", out)
	}
}
