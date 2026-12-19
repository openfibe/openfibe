package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Заблокированное дерево с удалённой директорией не попадает в кандидаты;
// путь с пробелом сохраняется в Path.
func TestProbe50PruneLockedAndSpaces(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, "main")
	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}
	g := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = main
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	g("init", "-b", "main")
	g("config", "user.name", "t")
	g("config", "user.email", "t@e.x")
	g("commit", "--allow-empty", "-m", "i")
	ctx := context.Background()
	r := gitx.NewRepo(main)
	locked := filepath.Join(root, "locked")
	sp := filepath.Join(root, "sp ace")
	if err := r.AddWorktreeBranch(ctx, locked, "l", "main"); err != nil {
		t.Fatal(err)
	}
	if err := r.AddWorktreeBranch(ctx, sp, "s", "main"); err != nil {
		t.Fatal(err)
	}
	g("worktree", "lock", locked)
	os.RemoveAll(locked)
	os.RemoveAll(sp)
	c, err := r.PruneDryRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(c) != 1 || c[0].Path != sp {
		t.Fatalf("got %+v", c)
	}
	if c[0].Reason == "" || c[0].ID == "" {
		t.Fatalf("empty fields: %+v", c[0])
	}
}
