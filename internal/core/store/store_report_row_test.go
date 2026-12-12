package store_test

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/store"
)

// Строка сводки форматируется в Go: половина округляется к чётному, как в fmt.
func TestReportRow(t *testing.T) {
	c := store.Cell{Workflow: "best_of_n", Executor: "cli", N: 8, Statuses: map[string]int{"READY_FOR_REVIEW": 5, "INTERRUPTED": 1},
		JudgeRejectedGreen: 1, Repairs: 2, AvgPaidCalls: 0.25, AvgWallSec: 42.25}
	want := []string{"class not set", "best_of_n", "—", "cli", "8", "5", "0", "0", "0", "1", "1 (12%)", "2 (25%)", "0 (0%)", "0.2", "42.2 s", "not enough data"}
	if got := store.ReportRow(c); !slices.Equal(got, want) {
		t.Errorf("строка:\n%q\n%q", got, want)
	}
	if len(store.ReportColumns) != len(want) {
		t.Errorf("столбцов %d", len(store.ReportColumns))
	}
	c.Reliable, c.Class, c.LocalModel = true, "bugfix", "qwen"
	if got := store.ReportRow(c); got[0] != "bugfix" || got[2] != "qwen" || got[15] != "" {
		t.Errorf("достаточно данных: %q", got)
	}
}
