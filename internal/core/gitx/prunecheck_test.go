package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPruneCheckedCheckErrorLeavesRegistrations: ошибка из check возвращается
// как есть, ничего не удаляется, registrations на месте; check видит всех
// кандидатов dry run.
func TestPruneCheckedCheckErrorLeavesRegistrations(t *testing.T) {
	main := initWtRepo(t)
	root := evalRoot(t, main)
	r := NewRepo(main)
	ctx := context.Background()

	dirs := []string{filepath.Join(root, "wt1"), filepath.Join(root, "wt2")}
	for _, dir := range dirs {
		name := filepath.Base(dir)
		if err := r.AddWorktreeBranch(ctx, dir, name, "main"); err != nil {
			t.Fatalf("add worktree %s: %v", name, err)
		}
	}
	for _, dir := range dirs {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}

	boom := errors.New("boom")
	var got []PruneCandidate
	err := r.PruneChecked(ctx, func(cands []PruneCandidate) error {
		got = cands
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("PruneChecked err = %v, want %v", err, boom)
	}
	if len(got) != 2 {
		t.Fatalf("check got %d candidates, want 2: %+v", len(got), got)
	}
	for _, c := range got {
		if c.Path == "" || c.Reason == "" {
			t.Errorf("candidate %+v: пустой Path или Reason", c)
		}
	}
	// Отказ check: ничего не удалено, registrations на месте.
	for _, dir := range dirs {
		id := filepath.Base(dir)
		if _, err := os.Stat(filepath.Join(main, ".git", "worktrees", id)); err != nil {
			t.Errorf("registration %s удалена при отказе check: %v", id, err)
		}
	}
}

// TestPruneCheckedNilCheckPrunes: check без ошибки — регистрации удаляются,
// каталог worktrees восстановлен, git worktree list показывает только основную.
func TestPruneCheckedNilCheckPrunes(t *testing.T) {
	main := initWtRepo(t)
	root := evalRoot(t, main)
	r := NewRepo(main)
	ctx := context.Background()

	dir := filepath.Join(root, "wt1")
	if err := r.AddWorktreeBranch(ctx, dir, "w1", "main"); err != nil {
		t.Fatalf("add worktree: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	called := false
	err := r.PruneChecked(ctx, func(cands []PruneCandidate) error {
		called = true
		if len(cands) != 1 || cands[0].ID != "wt1" {
			t.Errorf("check candidates = %+v, want один wt1", cands)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("PruneChecked: %v", err)
	}
	if !called {
		t.Fatal("check не вызван")
	}
	if _, err := os.Stat(filepath.Join(main, ".git", "worktrees", "wt1")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("registration wt1 всё ещё на месте после prune: %v", err)
	}
	if _, err := os.Stat(filepath.Join(main, ".git", "worktrees")); err != nil {
		t.Errorf("каталог worktrees не восстановлен: %v", err)
	}
	if out := runGit(t, main, "worktree", "list"); strings.Contains(out, "wt1") {
		t.Errorf("worktree wt1 всё ещё в списке: %s", out)
	}
}

// TestPruneCheckedWaitsForLock: пока другая горутина держит LockWorktrees того
// же реестра, PruneChecked не завершается; после unlock — завершается и чистит.
func TestPruneCheckedWaitsForLock(t *testing.T) {
	main := initWtRepo(t)
	root := evalRoot(t, main)
	l := NewWorktreeLocks()
	a := NewRepoShared(main, l)
	ctx := context.Background()

	dir := filepath.Join(root, "wt1")
	if err := a.AddWorktreeBranch(ctx, dir, "w1", "main"); err != nil {
		t.Fatalf("add worktree: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}

	unlockA, err := a.LockWorktrees(ctx)
	if err != nil {
		t.Fatalf("lock a: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		done <- NewRepoShared(main, l).PruneChecked(ctx, func([]PruneCandidate) error { return nil })
	}()

	select {
	case err := <-done:
		t.Fatalf("PruneChecked завершился при занятом замке: %v", err)
	case <-time.After(250 * time.Millisecond):
		// Так и должно быть: PruneChecked ждёт unlock().
	}
	unlockA()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PruneChecked: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("PruneChecked не завершился после unlock")
	}
	if _, err := os.Stat(filepath.Join(main, ".git", "worktrees", "wt1")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("registration wt1 не удалена после prune: %v", err)
	}
}
