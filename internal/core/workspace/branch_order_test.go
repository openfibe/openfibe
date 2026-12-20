package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Ветка в другом ворктри отказывает раньше изменений копии: отказ ведёт к
// открытию того ворктри, а коммит его не снимет.
func TestBranchInOtherWorktreeBeforeTrackedChanges(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)
	wt := filepath.Join(filepath.Dir(tmp), "other-wt")
	realGit(t, ctx, tmp, "worktree", "add", wt, "-b", "w")
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	var tracked string
	for _, e := range entries {
		if !e.IsDir() {
			tracked = e.Name()
			break
		}
	}
	if tracked == "" {
		t.Fatal("no tracked file in the test repo")
	}
	if err := os.WriteFile(filepath.Join(tmp, tracked), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)
	err = svc.Switch(ctx, tmp, "w")
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Kind != RefusalBranchInOtherWorktr {
		t.Fatalf("err = %v, want branch_in_other_worktree", err)
	}
	if ref.Path != evalp(t, wt) || ref.Missing {
		t.Errorf("refusal = %+v, want path %s", ref, evalp(t, wt))
	}
}
