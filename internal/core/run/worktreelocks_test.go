package run

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// TestEngineWorktreeLocks: у Engine есть общий реестр мьютексов git worktree;
// WithWorktreeLocks меняет его (nil сохраняет прежний) и возвращает сам Engine.
func TestEngineWorktreeLocks(t *testing.T) {
	e := NewEngine(nil, nil)
	if e.WorktreeLocks() == nil {
		t.Fatal("new engine has no worktree locks registry")
	}
	if got := e.WithWorktreeLocks(nil); got != e {
		t.Error("WithWorktreeLocks(nil) must return the engine itself")
	}
	if e.WorktreeLocks() == nil {
		t.Fatal("WithWorktreeLocks(nil) dropped the registry")
	}

	l := gitx.NewWorktreeLocks()
	if got := e.WithWorktreeLocks(l); got != e {
		t.Error("WithWorktreeLocks must return the engine itself")
	}
	if e.WorktreeLocks() != l {
		t.Error("WithWorktreeLocks did not set the registry")
	}

	if got := e.WithWorktreeLocks(nil); got != e {
		t.Error("WithWorktreeLocks(nil) must return the engine itself")
	}
	if e.WorktreeLocks() != l {
		t.Error("WithWorktreeLocks(nil) must keep the previous registry")
	}

	// У двух Engine реестры независимы.
	e2 := NewEngine(nil, nil)
	if e2.WorktreeLocks() == nil {
		t.Fatal("new engine has no worktree locks registry")
	}
	if e2.WorktreeLocks() == l {
		t.Error("two engines share the same worktree locks registry")
	}
}
