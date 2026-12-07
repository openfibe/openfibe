package main

import (
	"strings"
	"testing"
)

// add-journal-executor: ячейки fibe report по исполнителю.

func TestCmdReportSplitsByExecutor(t *testing.T) {
	path := jcSetJournal(t)
	dir, key := jcRepo(t)
	a := jcEntry("a", key, "bugfix", "M", "READY_FOR_REVIEW")
	a.Executor = "cli"
	b := jcEntry("b", key, "bugfix", "M", "READY_FOR_REVIEW")
	b.Executor = "native"
	jcUpsert(t, path, a, b)
	code, out, errOut := jcReport(t, "--repo", dir, "--json")
	if code != 0 {
		t.Fatalf("код %d: %s", code, errOut)
	}
	cs := jcCells(t, out)
	if len(cs) != 2 || cs[0].Executor != "cli" || cs[1].Executor != "native" || cs[0].N != 1 || cs[1].N != 1 {
		t.Fatalf("ячейки: %+v", cs)
	}
	code, out, _ = jcReport(t, "--repo", dir)
	if code != 0 || !strings.Contains(out, "исполнитель") || !strings.Contains(out, "native") {
		t.Fatalf("текст отчёта без колонки исполнителя:\n%s", out)
	}
}
