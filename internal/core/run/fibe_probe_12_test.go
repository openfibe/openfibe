package run

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Зонд: исполнитель строки — у первого free-кандидата, даже если он пустой (это cli),
// а не у следующих кандидатов; порядок — по порядку среза.
func TestProbeJournalExecutorFirstFreeWins(t *testing.T) {
	cands := []swarm.CandidateResult{
		{Index: 1, Lane: config.LanePaid, Executor: "native"},
		{Index: 2, Lane: config.LaneFree},
		{Index: 3, Lane: config.LaneFree, Executor: "native"},
	}
	if e := journalEntry(&RunReport{Candidates: cands}, "/r"); e.Executor != "cli" {
		t.Fatalf("executor = %q, ожидали cli", e.Executor)
	}
	cands2 := []swarm.CandidateResult{
		{Index: 1, Lane: config.LanePaid},
		{Index: 2, Lane: config.LaneFree, Executor: "native"},
		{Index: 3, Lane: config.LaneFree, Executor: "cli"},
	}
	if e := journalEntry(&RunReport{Candidates: cands2}, "/r"); e.Executor != "native" {
		t.Fatalf("executor = %q, ожидали native", e.Executor)
	}
}
