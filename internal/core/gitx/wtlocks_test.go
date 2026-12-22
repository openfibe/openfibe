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

// initWtRepo создаёт репозиторий с одним коммитом в t.TempDir и возвращает его каталог.
func initWtRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "test")
	runGit(t, dir, "config", "user.email", "test@local")
	writeTestFile(t, filepath.Join(dir, "f.txt"), "x\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-qm", "initial")
	return dir
}

// TestWorktreeLocksForKey: главный каталог, связанная рабочая копия, подкаталог и
// симлинк дают один и тот же мьютекс; чужой репозиторий — другой; обычный каталог
// без git — ошибка *GitError.
func TestWorktreeLocksForKey(t *testing.T) {
	main := initWtRepo(t)
	wt := filepath.Join(main, "wt")
	runGit(t, main, "worktree", "add", wt, "-b", "w")
	sub := filepath.Join(main, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(main, link); err != nil {
		t.Fatal(err)
	}
	other := initWtRepo(t)

	l := NewWorktreeLocks()
	ctx := context.Background()
	mainMu, err := l.For(ctx, main)
	if err != nil {
		t.Fatalf("resolve key of main worktree: %v", err)
	}
	if mainMu == nil {
		t.Fatal("no mutex for main worktree")
	}
	wtMu, err := l.For(ctx, wt)
	if err != nil {
		t.Fatalf("resolve key of linked worktree: %v", err)
	}
	if wtMu != mainMu {
		t.Error("linked worktree has a different mutex than the main one")
	}
	subMu, err := l.For(ctx, sub)
	if err != nil {
		t.Fatalf("resolve key of subdirectory: %v", err)
	}
	if subMu != mainMu {
		t.Error("subdirectory has a different mutex than the main one")
	}
	linkMu, err := l.For(ctx, link)
	if err != nil {
		t.Fatalf("resolve key through symlink: %v", err)
	}
	if linkMu != mainMu {
		t.Error("symlink to the main directory has a different mutex than the main one")
	}
	otherMu, err := l.For(ctx, other)
	if err != nil {
		t.Fatalf("resolve key of unrelated repository: %v", err)
	}
	if otherMu == mainMu {
		t.Error("unrelated repository shares the mutex of the first one")
	}

	// Обычный каталог без git — типизированная ошибка.
	plain := t.TempDir()
	_, err = l.For(ctx, plain)
	if err == nil {
		t.Fatal("expected an error for a plain directory without git")
	}
	var gitErr *GitError
	if !errors.As(err, &gitErr) {
		t.Fatalf("error is not *GitError: %v", err)
	}
}

// TestWorktreeLocksSharedRepoBlocks: два репозитория с одним реестром сериализуются:
// после a.LockWorktrees вызов b.LockWorktrees ждёт разблокировки.
func TestWorktreeLocksSharedRepoBlocks(t *testing.T) {
	main := initWtRepo(t)
	wt := filepath.Join(main, "wt")
	runGit(t, main, "worktree", "add", wt, "-b", "w")

	l := NewWorktreeLocks()
	a := NewRepoShared(main, l)
	b := NewRepoShared(wt, l)
	ctx := context.Background()

	unlockA, err := a.LockWorktrees(ctx)
	if err != nil {
		t.Fatalf("lock a: %v", err)
	}
	defer unlockA()

	done := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		unlock, lErr := b.LockWorktrees(ctx)
		if lErr != nil {
			errCh <- lErr
			return
		}
		unlock()
		close(done)
	}()

	select {
	case <-done:
		t.Error("b.LockWorktrees returned while a holds the shared lock")
	case lErr := <-errCh:
		t.Fatalf("lock b failed: %v", lErr)
	case <-time.After(250 * time.Millisecond):
		// Так и должно быть: b ждёт unlock().
	}

	unlockA()
	select {
	case <-done:
	case lErr := <-errCh:
		t.Fatalf("lock b failed: %v", lErr)
	case <-time.After(10 * time.Second):
		t.Error("b.LockWorktrees did not return after unlock")
	}
}

// TestWorktreeLocksPlainRepoNoBlock: два независимых Repo без реестра не блокируют
// друг друга (как и сейчас), в том числе через NewRepoShared с nil-реестром.
func TestWorktreeLocksPlainRepoNoBlock(t *testing.T) {
	main := initWtRepo(t)
	ctx := context.Background()

	r1 := NewRepo(main)
	r2 := NewRepo(main)
	unlock1, err := r1.LockWorktrees(ctx)
	if err != nil {
		t.Fatalf("lock r1: %v", err)
	}
	defer unlock1()

	done := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		unlock, lErr := r2.LockWorktrees(ctx)
		if lErr != nil {
			errCh <- lErr
			return
		}
		unlock()
		close(done)
	}()

	select {
	case <-done:
	case lErr := <-errCh:
		t.Fatalf("lock r2 failed: %v", lErr)
	case <-time.After(500 * time.Millisecond):
		t.Error("two NewRepo instances block each other without a registry")
	}

	// NewRepoShared с nil-реестром ведёт себя как NewRepo.
	n1 := NewRepoShared(main, nil)
	n2 := NewRepoShared(main, nil)
	unlockN1, err := n1.LockWorktrees(ctx)
	if err != nil {
		t.Fatalf("lock n1: %v", err)
	}
	defer unlockN1()
	done2 := make(chan struct{})
	go func() {
		unlock, lErr := n2.LockWorktrees(ctx)
		if lErr != nil {
			errCh <- lErr
			return
		}
		unlock()
		close(done2)
	}()
	select {
	case <-done2:
	case <-time.After(500 * time.Millisecond):
		t.Error("NewRepoShared with nil registry blocks like it should not")
	}
}

func TestLinkedWorktreesShareExclude(t *testing.T) {
	main := initWtRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	runGit(t, main, "worktree", "add", "--detach", linked, "HEAD")
	locks := NewWorktreeLocks()
	done := make(chan error, 8)
	start := make(chan struct{})
	for i := range cap(done) {
		repo := NewRepoShared([]string{main, linked}[i%2], locks)
		go func() { <-start; done <- repo.excludeFibeDir(t.Context()) }()
	}
	close(start)
	for range cap(done) {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	data, err := os.ReadFile(filepath.Join(main, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "\n.fibe/\n") != 1 {
		t.Fatal(string(data))
	}
}
