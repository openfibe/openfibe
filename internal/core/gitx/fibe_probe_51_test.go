package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// RegisteredAt вне git — ошибка; в главном дереве при наличии связанных — ok=false.
func TestProbe51RegisteredAtEdges(t *testing.T) {
	ctx := context.Background()
	if _, ok, err := gitx.NewRepo(t.TempDir()).RegisteredAt(ctx); err == nil || ok {
		t.Fatalf("want error outside git, ok=%v err=%v", ok, err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, "main")
	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, a := range [][]string{
		{"init", "-b", "main"}, {"config", "user.name", "t"}, {"config", "user.email", "t@e.x"},
		{"commit", "--allow-empty", "-m", "i"},
	} {
		c := exec.Command("git", a...)
		c.Dir = main
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
	}
	r := gitx.NewRepo(main)
	if err := r.AddWorktreeBranch(ctx, filepath.Join(root, "w"), "w", "main"); err != nil {
		t.Fatal(err)
	}
	tm, ok, err := r.RegisteredAt(ctx)
	if err != nil || ok || !tm.IsZero() {
		t.Fatalf("main: %v %v %v", tm, ok, err)
	}
	lw := gitx.NewRepo(filepath.Join(root, "w"))
	if _, ok, err := lw.RegisteredAt(ctx); err != nil || !ok {
		t.Fatalf("linked: ok=%v err=%v", ok, err)
	}
}
