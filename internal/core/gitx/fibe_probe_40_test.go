package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: LocalBranches — сортировка, вложенные имена, SHA; без веток — пусто.
func TestProbe40LocalBranches(t *testing.T) {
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
	r := gitx.NewRepo(dir)
	ctx := context.Background()
	got, err := r.LocalBranches(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("unborn: %+v, %v", got, err)
	}
	run("commit", "-q", "--allow-empty", "-m", "one")
	first := run("rev-parse", "HEAD")
	run("branch", "zeta")
	run("branch", "a/b/c")
	run("commit", "-q", "--allow-empty", "-m", "two")
	second := run("rev-parse", "HEAD")
	run("branch", "feature/x")
	run("tag", "sometag")
	got, err = r.LocalBranches(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []gitx.LocalBranch{
		{Name: "a/b/c", SHA: first},
		{Name: "feature/x", SHA: second},
		{Name: "main", SHA: second},
		{Name: "zeta", SHA: first},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] got %+v want %+v", i, got[i], want[i])
		}
	}
	if len(got[0].SHA) != 40 {
		t.Errorf("sha not full: %q", got[0].SHA)
	}
}
