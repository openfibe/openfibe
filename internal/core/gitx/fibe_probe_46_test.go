package gitx_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: разошедшиеся ветки — счётчики в обе стороны, self-merged, несуществующая база.
func TestProbe46DivergedCounts(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("commit", "-q", "--allow-empty", "-m", "x")
	run("checkout", "-q", "-b", "f")
	run("commit", "-q", "--allow-empty", "-m", "a")
	run("commit", "-q", "--allow-empty", "-m", "b")
	run("checkout", "-q", "main")
	run("commit", "-q", "--allow-empty", "-m", "m1")
	r := gitx.NewRepo(dir)
	ctx := context.Background()
	if m, err := r.IsMerged(ctx, "f", "refs/heads/main"); err != nil || m {
		t.Fatalf("IsMerged: %v %v", m, err)
	}
	if n, err := r.CountUnmerged(ctx, "f", "refs/heads/main"); err != nil || n != 2 {
		t.Fatalf("f/main: %d %v", n, err)
	}
	if n, err := r.CountUnmerged(ctx, "main", "refs/heads/f"); err != nil || n != 1 {
		t.Fatalf("main/f: %d %v", n, err)
	}
	if m, err := r.IsMerged(ctx, "main", "refs/heads/main"); err != nil || !m {
		t.Fatalf("self: %v %v", m, err)
	}
	var ge *gitx.GitError
	if _, err := r.CountUnmerged(ctx, "f", "refs/heads/nope"); !errors.As(err, &ge) {
		t.Fatalf("nope: %v", err)
	}
}
