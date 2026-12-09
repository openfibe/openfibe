package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Тесты требования «Текстовый итог прерванного платного кандидата»
// (change keep-paid-patch-on-interrupt).

// giLine возвращает строку итога, которая после отступа начинается с prefix.
func giLine(t *testing.T, out, prefix string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), prefix) {
			return l
		}
	}
	t.Fatalf("в итоге нет строки %q:\n%s", prefix, out)
	return ""
}

const giKept = "paid patch kept (gate not finished): "

// Сценарий «Прерванный гейт в итоге».
func TestSummaryShowsInterruptedGate(t *testing.T) {
	dir := filepath.Join("some", "run-dir")
	rep := &run.RunReport{
		TaskID: "x",
		Status: run.StatusInterrupted,
		RunDir: dir,
		Candidates: []swarm.CandidateResult{
			{Index: 1, GatePassed: true},
			{Index: 2},
			{Index: 3, GateInterrupted: true},
		},
		Escalated:  true,
		Escalation: &swarm.CandidateResult{Index: 22, Model: "paid-model", GateInterrupted: true},
	}
	out := captureSummary(t, func() { printRunSummary(rep) })

	for _, prefix := range []string{"c3 ", "escalate(1)"} {
		l := giLine(t, out, prefix)
		if !strings.Contains(l, "gate=interrupted") || strings.Contains(l, "gate=false") {
			t.Fatalf("строка %q должна показывать gate=interrupted: %q", prefix, l)
		}
	}
	if l := giLine(t, out, "c1 "); !strings.Contains(l, "gate=true") {
		t.Fatalf("зелёный кандидат: %q", l)
	}
	if l := giLine(t, out, "c2 "); !strings.Contains(l, "gate=false") {
		t.Fatalf("красный кандидат: %q", l)
	}
	var kept []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, giKept) {
			kept = append(kept, strings.TrimSpace(l))
		}
	}
	want := []string{giKept + filepath.Join(dir, "c3.patch"), giKept + filepath.Join(dir, "escalate.patch")}
	if len(kept) != 2 || kept[0] != want[0] || kept[1] != want[1] {
		t.Fatalf("строки о сохранённых патчах: %q, ожидали %q", kept, want)
	}
	if strings.Contains(out, "no result") {
		t.Fatalf("у эскалации есть запись — строки без результата быть не должно:\n%s", out)
	}
}

// Сценарий «Отчёт без прерванного гейта».
func TestSummaryWithoutInterruptedGate(t *testing.T) {
	rep := &run.RunReport{
		TaskID: "x",
		RunDir: "d",
		Candidates: []swarm.CandidateResult{
			{Index: 1, GatePassed: true},
			{Index: 2},
		},
		Escalated:  true,
		Escalation: &swarm.CandidateResult{Index: 22, Model: "paid-model"},
	}
	out := captureSummary(t, func() { printRunSummary(rep) })
	if strings.Contains(out, "paid patch kept") || strings.Contains(out, "interrupted") {
		t.Fatalf("без прерванного гейта строк о нём быть не должно:\n%s", out)
	}
	if l := giLine(t, out, "escalate(1)"); !strings.Contains(l, "gate=false") {
		t.Fatalf("красная эскалация: %q", l)
	}
}

// Сценарий «Эскалация без результата».
func TestSummaryEscalationWithoutResult(t *testing.T) {
	rep := &run.RunReport{TaskID: "x", Status: run.StatusInterrupted, Escalated: true, PaidCalls: 1}
	out := captureSummary(t, func() { printRunSummary(rep) })
	if !strings.Contains(out, "  escalate(1): no result (paid call counted)\n") {
		t.Fatalf("нет строки эскалации без результата:\n%s", out)
	}
	if strings.Contains(out, "budget exhausted") || strings.Contains(out, "paid patch kept") {
		t.Fatalf("итог называет неверную причину:\n%s", out)
	}
}
