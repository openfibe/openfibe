package gitx_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: значения, начинающиеся с "-", в CountUnreachable отвергаются как *GitError.
func TestProbe44OptionLikeArgsRejected(t *testing.T) {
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
	r := gitx.NewRepo(dir)
	ctx := context.Background()
	var ge *gitx.GitError
	if _, err := r.CountUnreachable(ctx, "--all", ""); !errors.As(err, &ge) {
		t.Errorf("oid --all: %v", err)
	}
	if _, err := r.CountUnreachable(ctx, "HEAD", "--all"); !errors.As(err, &ge) {
		t.Errorf("baseRef --all: %v", err)
	}
}
