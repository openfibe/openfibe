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

func probe38Repo(t *testing.T) (string, *gitx.Repo) {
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

// Несуществующая базовая ветка → *GitError; пустая директория и путь с пробелом допустимы.
func TestProbe38AddEdges(t *testing.T) {
	root, r := probe38Repo(t)
	ctx := context.Background()
	err := r.AddWorktreeBranch(ctx, filepath.Join(root, "a"), "wa", "nope")
	var ge *gitx.GitError
	if !errors.As(err, &ge) || ge.Stderr == "" {
		t.Fatalf("want GitError with stderr, got %v", err)
	}
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := r.AddWorktreeBranch(ctx, empty, "we", "main"); err != nil {
		t.Fatalf("empty dir: %v", err)
	}
	sp := filepath.Join(root, "with space")
	if err := r.AddWorktreeBranch(ctx, sp, "ws", "main"); err != nil {
		t.Fatalf("space dir: %v", err)
	}
}
