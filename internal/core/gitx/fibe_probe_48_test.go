package gitx_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Реестр не может определить ключ → LockWorktrees возвращает *GitError.
func TestProbe48LockErrorOnPlainDir(t *testing.T) {
	r := gitx.NewRepoShared(t.TempDir(), gitx.NewWorktreeLocks())
	unlock, err := r.LockWorktrees(context.Background())
	if err == nil {
		unlock()
		t.Fatal("expected error")
	}
	var ge *gitx.GitError
	if !errors.As(err, &ge) {
		t.Fatalf("want GitError, got %T", err)
	}
}

// nil-реестр: работает даже вне git, повторная блокировка после unlock.
func TestProbe48NilRegistryPlainDir(t *testing.T) {
	r := gitx.NewRepoShared(t.TempDir(), nil)
	for i := 0; i < 2; i++ {
		unlock, err := r.LockWorktrees(context.Background())
		if err != nil {
			t.Fatalf("lock: %v", err)
		}
		unlock()
	}
}

// Один и тот же Repo без реестра сериализует сам себя.
func TestProbe48SameRepoBlocksItself(t *testing.T) {
	r := gitx.NewRepo(t.TempDir())
	unlock, err := r.LockWorktrees(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan struct{})
	go func() {
		u, _ := r.LockWorktrees(context.Background())
		close(got)
		u()
	}()
	select {
	case <-got:
		t.Fatal("second lock acquired while held")
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("second lock never acquired")
	}
}
