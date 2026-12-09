package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Проба: порядок строк «kept» — кандидаты по порядку, затем эскалация, всё до Judge;
// repair1 не меняется; путь строится по Index кандидата.
func TestProbe22KeptLinesOrderAndRepairUnchanged(t *testing.T) {
	dir := filepath.Join("r", "dir")
	rep := &run.RunReport{
		TaskID: "x", RunDir: dir, Escalated: true,
		Candidates: []swarm.CandidateResult{
			{Index: 7, GateInterrupted: true, DiffLines: 5},
			{Index: 4, GateInterrupted: true},
		},
		Repair:     &swarm.CandidateResult{Index: 9, GateInterrupted: true},
		Escalation: &swarm.CandidateResult{Index: 22, GateInterrupted: true},
		Judge:      &selector.JudgeVerdict{},
	}
	out := captureSummary(t, func() { printRunSummary(rep) })
	const prefix = "  paid patch kept (gate not finished): "
	var kept []string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, prefix) {
			kept = append(kept, strings.TrimPrefix(l, prefix))
		}
	}
	want := []string{filepath.Join(dir, "c7.patch"), filepath.Join(dir, "c4.patch"), filepath.Join(dir, "escalate.patch")}
	if strings.Join(kept, "|") != strings.Join(want, "|") {
		t.Fatalf("kept=%q want=%q\n%s", kept, want, out)
	}
	if strings.LastIndex(out, "paid patch kept") > strings.Index(out, "Judge:") {
		t.Fatalf("строки kept должны быть до Judge:\n%s", out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "repair1:") && strings.Contains(l, "interrupted") {
			t.Fatalf("repair1 не меняется: %q", l)
		}
	}
}
