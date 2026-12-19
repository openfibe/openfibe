package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: origin/HEAD на чужой remote игнорируется; origin/main приоритетнее локальной main.
func TestProbe42OriginPreferredAndForeignIgnored(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	run("commit", "-q", "--allow-empty", "-m", "x")
	run("update-ref", "refs/remotes/upstream/x", "HEAD")
	run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/upstream/x")
	r := gitx.NewRepo(dir)
	ctx := context.Background()
	b, ok, err := r.DetectBase(ctx)
	if err != nil || !ok || b != (gitx.BaseBranch{Ref: "refs/heads/main", Name: "main", Short: "main"}) {
		t.Fatalf("foreign: %+v %v %v", b, ok, err)
	}
	run("update-ref", "refs/remotes/origin/main", "HEAD")
	run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	b, ok, err = r.DetectBase(ctx)
	if err != nil || !ok || b != (gitx.BaseBranch{Ref: "refs/remotes/origin/main", Name: "origin/main", Short: "main"}) {
		t.Fatalf("origin: %+v %v %v", b, ok, err)
	}
}
