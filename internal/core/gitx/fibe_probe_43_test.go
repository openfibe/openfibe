package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: пустой репозиторий (unborn main) — базы нет; main приоритетнее master.
func TestProbe43MainBeatsMasterAndUnborn(t *testing.T) {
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
	r := gitx.NewRepo(dir)
	ctx := context.Background()
	b, ok, err := r.DetectBase(ctx)
	if err != nil || ok {
		t.Fatalf("unborn: %+v %v %v", b, ok, err)
	}
	run("commit", "-q", "--allow-empty", "-m", "x")
	run("branch", "master")
	b, ok, err = r.DetectBase(ctx)
	if err != nil || !ok || b.Ref != "refs/heads/main" {
		t.Fatalf("both: %+v %v %v", b, ok, err)
	}
}
