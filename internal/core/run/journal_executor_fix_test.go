package run

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-journal-executor (ревью 1ed97cf): исполнитель прогона без кандидатов.

func TestJournalEntryLocalExecutorWithoutCandidates(t *testing.T) {
	if e := journalEntry(&RunReport{LocalExecutor: "native"}, "/r"); e.Executor != "native" {
		t.Fatalf("прогон native без кандидатов: %q", e.Executor)
	}
	cands := []swarm.CandidateResult{{Index: 1, Lane: config.LaneFree, Executor: "cli"}}
	if e := journalEntry(&RunReport{LocalExecutor: "native", Candidates: cands}, "/r"); e.Executor != "native" {
		t.Fatalf("local_executor важнее кандидатов: %q", e.Executor)
	}
}

func TestReportHasLocalExecutor(t *testing.T) {
	for _, tc := range []struct{ field, want string }{{"", "native"}, {"cli", "cli"}, {"native", "native"}} {
		rep, _ := jeRunWithExecutor(t, tc.field)
		if got := readReportMap(t, rep.RunDir)["local_executor"]; got != tc.want {
			t.Fatalf("local_executor при executor=%q: %v", tc.field, got)
		}
	}
}
