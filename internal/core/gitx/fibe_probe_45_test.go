package gitx_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: отменённый контекст даёт *GitError во всех методах.
func TestProbe45CancelledContextIsGitError(t *testing.T) {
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
	run("branch", "f")
	r := gitx.NewRepo(dir)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var ge *gitx.GitError
	if _, err := r.IsMerged(ctx, "f", "refs/heads/main"); !errors.As(err, &ge) {
		t.Errorf("IsMerged: %v", err)
	}
	if _, err := r.CountUnmerged(ctx, "f", "refs/heads/main"); !errors.As(err, &ge) {
		t.Errorf("CountUnmerged: %v", err)
	}
	if _, err := r.CountUnreachable(ctx, "HEAD", ""); !errors.As(err, &ge) {
		t.Errorf("CountUnreachable: %v", err)
	}
	if _, _, err := r.DetectBase(ctx); !errors.As(err, &ge) {
		t.Errorf("DetectBase: %v", err)
	}
}
