package run_test

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/run"
)

func TestProbe29EngineRegistries(t *testing.T) {
	e1, e2 := run.NewEngine(nil, nil), run.NewEngine(nil, nil)
	if e1.WorktreeLocks() == e2.WorktreeLocks() {
		t.Fatal("engines share a registry by default")
	}
	l1, l2 := gitx.NewWorktreeLocks(), gitx.NewWorktreeLocks()
	if e1.WithWorktreeLocks(l1).WithWorktreeLocks(nil).WorktreeLocks() != l1 {
		t.Fatal("nil must keep l1")
	}
	if e1.WithWorktreeLocks(l2) != e1 || e1.WorktreeLocks() != l2 {
		t.Fatal("replace failed")
	}
	e2.WithWorktreeLocks(l2)
	if e1.WorktreeLocks() != e2.WorktreeLocks() {
		t.Fatal("shared registry not shared")
	}
}
