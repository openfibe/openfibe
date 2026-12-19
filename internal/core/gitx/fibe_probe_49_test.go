package gitx_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func probe49Repo(t *testing.T) (string, *gitx.Repo) {
	t.Helper()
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
	return root, gitx.NewRepo(main)
}

// Неотслеживаемый файл: без force отказ, с force удаление; неизвестная директория → GitError.
func TestProbe49RemoveUntracked(t *testing.T) {
	root, r := probe49Repo(t)
	ctx := context.Background()
	dir := filepath.Join(root, "w")
	if err := r.AddWorktreeBranch(ctx, dir, "w", "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "u.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var ge *gitx.GitError
	if err := r.RemoveWorktree(ctx, dir, false); !errors.As(err, &ge) {
		t.Fatalf("want GitError, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "u.txt")); err != nil {
		t.Fatalf("file lost: %v", err)
	}
	if err := r.RemoveWorktree(ctx, dir, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("dir remains: %v", err)
	}
	if err := r.RemoveWorktree(ctx, filepath.Join(root, "ghost"), false); !errors.As(err, &ge) {
		t.Fatalf("want GitError for unknown dir, got %v", err)
	}
}
