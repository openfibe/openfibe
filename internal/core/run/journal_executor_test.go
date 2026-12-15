package run

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-journal-executor: исполнитель кандидата в отчёте и строке журнала.

func TestJournalEntryExecutor(t *testing.T) {
	cands := []swarm.CandidateResult{
		{Index: 1, Lane: config.LanePaid, Executor: "cli"},
		{Index: 2, Lane: config.LaneFree, Executor: "native"},
	}
	if e := journalEntry(&RunReport{Candidates: cands}, "/r"); e.Executor != "native" {
		t.Fatalf("локальный кандидат native: %q", e.Executor)
	}
	paid := []swarm.CandidateResult{{Index: 1, Lane: config.LanePaid, Executor: "native"}}
	if e := journalEntry(&RunReport{Candidates: paid}, "/r"); e.Executor != "native" {
		t.Fatalf("без бесплатной полосы — первый кандидат: %q", e.Executor)
	}
	old := []swarm.CandidateResult{{Index: 1, Lane: config.LaneFree}}
	if e := journalEntry(&RunReport{Candidates: old}, "/r"); e.Executor != "cli" {
		t.Fatalf("отчёт без executor у кандидата: %q", e.Executor)
	}
	if e := journalEntry(&RunReport{}, "/r"); e.Executor != "cli" {
		t.Fatalf("без кандидатов: %q", e.Executor)
	}
}

func jeRunWithExecutor(t *testing.T, executorField string) (*RunReport, *recJournal) {
	t.Helper()
	repoDir := initDemoRepo(t)
	spec := uxSpec(repoDir, "je-"+executorField)
	cfg := *spec.Config
	cfg.Profiles = map[string]config.Profile{}
	for k, p := range spec.Config.Profiles {
		if k == cfg.DefaultLocal {
			p.Executor = executorField
		}
		cfg.Profiles[k] = p
	}
	spec.Config = &cfg
	rj := &recJournal{}
	rep, err := NewEngine(winnerExec(), uxProber()).WithJournal(rj).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	return rep, rj
}

func TestCandidateExecutorInReport(t *testing.T) {
	for _, tc := range []struct{ field, want string }{{"", "native"}, {"cli", "cli"}, {"native", "native"}} {
		rep, rj := jeRunWithExecutor(t, tc.field)
		m := readReportMap(t, rep.RunDir)
		cands, _ := m["candidates"].([]any)
		if len(cands) == 0 {
			t.Fatal("нет кандидатов в report.json")
		}
		for _, c := range cands {
			if got := c.(map[string]any)["executor"]; got != tc.want {
				t.Fatalf("executor=%q профиля: кандидат %v", tc.field, got)
			}
		}
		if rj.calls() != 1 || rj.entries[0].Executor != tc.want {
			t.Fatalf("строка журнала при executor=%q: %+v", tc.field, rj.entries)
		}
	}
}
