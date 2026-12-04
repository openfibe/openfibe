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

func p2Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func p2Write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Файл создан и удалён, файл изменён и возвращён к исходному — в перечне их нет.
func TestProbeChangesNetZero(t *testing.T) {
	dir := t.TempDir()
	p2Git(t, dir, "init", "-q", "-b", "main")
	p2Git(t, dir, "config", "user.name", "t")
	p2Git(t, dir, "config", "user.email", "t@l")
	p2Write(t, filepath.Join(dir, "keep.go"), "package x\n")
	p2Git(t, dir, "add", "-A")
	p2Git(t, dir, "commit", "-qm", "base")
	base := p2Git(t, dir, "rev-parse", "HEAD")
	ctx := context.Background()
	ws, err := gitx.NewRepo(dir).CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: "p", Name: "w", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Cleanup(ctx) }()

	p2Write(t, filepath.Join(ws.Path, "tmp.go"), "x")
	_ = os.Remove(filepath.Join(ws.Path, "tmp.go"))
	p2Write(t, filepath.Join(ws.Path, "keep.go"), "other\n")
	p2Write(t, filepath.Join(ws.Path, "keep.go"), "package x\n")
	ch, err := ws.ChangesSince(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Added)+len(ch.Modified)+len(ch.Deleted) != 0 {
		t.Fatalf("ожидали пустой перечень, получили %+v", ch)
	}
}
