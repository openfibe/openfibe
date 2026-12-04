package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func p1Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func p1Write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Пути с пробелами и не-ASCII, вложенные каталоги; результат отсортирован и без кавычек.
func TestProbeChangesOddNames(t *testing.T) {
	dir := t.TempDir()
	p1Git(t, dir, "init", "-q", "-b", "main")
	p1Git(t, dir, "config", "user.name", "t")
	p1Git(t, dir, "config", "user.email", "t@l")
	p1Write(t, filepath.Join(dir, "go.mod"), "module x\n")
	p1Git(t, dir, "add", "-A")
	p1Git(t, dir, "commit", "-qm", "base")
	base := p1Git(t, dir, "rev-parse", "HEAD")
	ctx := context.Background()
	ws, err := gitx.NewRepo(dir).CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: "p", Name: "w", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Cleanup(ctx) }()

	p1Write(t, filepath.Join(ws.Path, "b dir", "файл тест.go"), "package x\n")
	p1Write(t, filepath.Join(ws.Path, "a", "deep", "er", "z.go"), "package x\n")
	p1Write(t, filepath.Join(ws.Path, "a", "b.go"), "package x\n")
	ch, err := ws.ChangesSince(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a/b.go", "a/deep/er/z.go", "b dir/файл тест.go"}
	if strings.Join(ch.Added, "|") != strings.Join(want, "|") {
		t.Fatalf("Added %q, ожидали %q", ch.Added, want)
	}
	if len(ch.Modified) != 0 || len(ch.Deleted) != 0 {
		t.Fatalf("лишнее: %+v", ch)
	}
}
