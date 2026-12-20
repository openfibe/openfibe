package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Подтверждённый план без предупреждения о риске потери detached-коммитов,
// а в свежем плане оно есть: очистка отказывает state_changed и ничего не трогает.
func TestPruneMissingWarningsChanged(t *testing.T) {
	ctx := context.Background()
	main := newPruneRepo(t, ctx)
	d := filepath.Join(main, "wd")
	realGit(t, ctx, main, "worktree", "add", "--detach", d)
	if err := os.WriteFile(filepath.Join(d, "x.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, ctx, d, "add", "x.txt")
	realGit(t, ctx, d, "commit", "-m", "lonely")
	if err := os.RemoveAll(d); err != nil {
		t.Fatal(err)
	}

	svc := newPruneSvc(t, &fakeSessions{}, &fakeRuns{}, &fakeTurns{})
	plan, err := svc.PlanPrune(ctx, main)
	if err != nil {
		t.Fatalf("PlanPrune: %v", err)
	}
	if len(plan.Warnings) != 1 || plan.Warnings[0].Kind != WarningDetachedUnreachable {
		t.Fatalf("plan warnings = %+v, want one detached_unreachable", plan.Warnings)
	}
	shown := plan
	shown.Warnings = nil // пользователь подтверждал план без предупреждения

	_, err = svc.PruneMissing(ctx, main, shown)
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Kind != RefusalStateChanged {
		t.Fatalf("err = %v, want state_changed", err)
	}
	if _, sErr := os.Stat(filepath.Join(main, ".git", "worktrees", "wd")); sErr != nil {
		t.Errorf("registration must stay: %v", sErr)
	}

	// С тем же планом, что показан, очистка проходит.
	if _, err := svc.PruneMissing(ctx, main, plan); err != nil {
		t.Fatalf("PruneMissing(plan): %v", err)
	}
}
