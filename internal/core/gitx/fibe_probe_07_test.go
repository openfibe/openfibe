package gitx_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func p7Workspace(t *testing.T) (*gitx.Workspace, string) {
	t.Helper()
	dir := t.TempDir()
	p1Git(t, dir, "init", "-q", "-b", "main")
	p1Git(t, dir, "config", "user.name", "t")
	p1Git(t, dir, "config", "user.email", "t@l")
	p1Write(t, filepath.Join(dir, "go.mod"), "module x\n")
	p1Write(t, filepath.Join(dir, "old", "base.go"), "package old\n")
	p1Git(t, dir, "add", "-A")
	p1Git(t, dir, "commit", "-qm", "base")
	base := p1Git(t, dir, "rev-parse", "HEAD")
	ctx := context.Background()
	ws, err := gitx.NewRepo(dir).CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: "p7", Name: "w", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Cleanup(context.Background()) })
	return ws, base
}

// Исполняемый, пустой, двоичный файл без перевода строки, имя с пробелом и не-ASCII — читаются байт в байт.
func TestProbeReadStagedContentVariants(t *testing.T) {
	ws, base := p7Workspace(t)
	ctx := context.Background()
	bin := string([]byte{0, 1, 2, 0xff, 'a', 0, 'z'})
	p1Write(t, filepath.Join(ws.Path, "empty_test.go"), "")
	p1Write(t, filepath.Join(ws.Path, "bin_test.go"), bin)
	p1Write(t, filepath.Join(ws.Path, "sub dir", "файл_test.go"), "x\n\n\n")
	p1Write(t, filepath.Join(ws.Path, "exec_test.go"), "#!/bin/sh\n")
	if err := os.Chmod(filepath.Join(ws.Path, "exec_test.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.ChangesSince(ctx, base); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"empty_test.go":        "",
		"bin_test.go":          bin,
		"sub dir/файл_test.go": "x\n\n\n",
		"exec_test.go":         "#!/bin/sh\n",
		"old/base.go":          "package old\n",
	}
	for rel, want := range cases {
		got, err := ws.ReadStaged(ctx, rel)
		if err != nil || string(got) != want {
			t.Errorf("%q: получили %q, %v; ожидали %q", rel, got, err, want)
		}
	}
}
