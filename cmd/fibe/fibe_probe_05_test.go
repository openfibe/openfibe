package main

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/selector"
)

// Все пути (включая с пробелами) перечислены через запятую в одной строке.
func TestProbeTamperNoteCommaSeparated(t *testing.T) {
	rep := &run.RunReport{TaskID: "x", Probes: &selector.ProbeMatrix{
		TamperedFiles: []string{"a b/x_test.go", "c.go", "d/e.go"},
	}}
	got := probeTamperNote(rep)
	if got == "" || strings.Contains(got, "\n") || !strings.Contains(got, "проигнорированы") {
		t.Fatalf("неверная строка: %q", got)
	}
	if !strings.Contains(got, "a b/x_test.go, c.go, d/e.go") && !strings.Contains(got, "a b/x_test.go,c.go,d/e.go") {
		t.Fatalf("пути должны идти через запятую по порядку: %q", got)
	}
}
