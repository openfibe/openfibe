package run

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// add-run-checksums, ревью 665d7a7: патчи кандидатов роя сверяются и тогда,
// когда судится только repair-кандидат (решение 1), и раньше repair1.patch.

func TestSelectTaskSwarmPatchMismatchWithRepair(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runRepairJudgeUnavailable(t, repoDir, "cs-rep-c1")
	p := filepath.Join(prev.RunDir, "c1.patch")
	csWrite(t, p, readFile(t, p)+"\n"+staleMarker+"\n")
	before := paidCallsOnDisk(t, prev.RunDir)

	ex := &selectExec{answer: judgeOnlyA}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-rep-c1"))
	csAssertRefused(t, err, ex, repoDir, "cs-rep-c1", "c1.patch")
	if after := paidCallsOnDisk(t, prev.RunDir); after != before {
		t.Fatalf("paid_calls не должен меняться: было %v, стало %v", before, after)
	}
}

func TestSelectTaskSwarmPatchMismatchNamedBeforeRepair(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runRepairJudgeUnavailable(t, repoDir, "cs-rep-two")
	for _, n := range []string{"c2.patch", "repair1.patch"} {
		p := filepath.Join(prev.RunDir, n)
		csWrite(t, p, readFile(t, p)+"\n"+staleMarker+"\n")
	}

	ex := &selectExec{answer: judgeOnlyA}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-rep-two"))
	csAssertRefused(t, err, ex, repoDir, "cs-rep-two", "c2.patch")
	if strings.Contains(err.Error(), "repair1.patch") {
		t.Fatalf("ошибка называет первый несовпавший файл (c2.patch), а не repair1.patch: %v", err)
	}
}
