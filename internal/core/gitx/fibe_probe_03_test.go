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

func p3Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func p3Write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Изменение и удаление, закоммиченные в рабочей копии, видны относительно base; повторный вызов даёт тот же результат.
func TestProbeChangesCommittedAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	p3Git(t, dir, "init", "-q", "-b", "main")
	p3Git(t, dir, "config", "user.name", "t")
	p3Git(t, dir, "config", "user.email", "t@l")
	p3Write(t, filepath.Join(dir, "keep.go"), "package x\n")
	p3Write(t, filepath.Join(dir, "sub", "fibe_probe_01_test.go"), "package x\n")
	p3Git(t, dir, "add", "-A")
	p3Git(t, dir, "commit", "-qm", "base")
	base := p3Git(t, dir, "rev-parse", "HEAD")
	ctx := context.Background()
	ws, err := gitx.NewRepo(dir).CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: "p", Name: "w", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Cleanup(ctx) }()

	p3Write(t, filepath.Join(ws.Path, "sub", "fibe_probe_01_test.go"), "package x\n// tamper\n")
	if err := os.Remove(filepath.Join(ws.Path, "keep.go")); err != nil {
		t.Fatal(err)
	}
	p3Write(t, filepath.Join(ws.Path, "sub", "fibe_probe_02_test.go"), "package x\n")
	p3Git(t, ws.Path, "add", "-A")
	p3Git(t, ws.Path, "commit", "-qm", "agent")
	for i := 0; i < 2; i++ {
		ch, err := ws.ChangesSince(ctx, base)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Join(ch.Added, ",") + ";" + strings.Join(ch.Modified, ",") + ";" + strings.Join(ch.Deleted, ",")
		want := "sub/fibe_probe_02_test.go;sub/fibe_probe_01_test.go;keep.go"
		if got != want {
			t.Fatalf("вызов %d: получили %q, ожидали %q", i, got, want)
		}
	}
}
