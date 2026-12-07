package gitx_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Снимок без git — ошибка, но не ErrNotRegularFile.
func TestProbeReadStagedIsolatedSnapshot(t *testing.T) {
	dir := t.TempDir()
	p1Git(t, dir, "init", "-q", "-b", "main")
	p1Git(t, dir, "config", "user.name", "t")
	p1Git(t, dir, "config", "user.email", "t@l")
	p1Write(t, filepath.Join(dir, "a.go"), "package a\n")
	p1Git(t, dir, "add", "-A")
	p1Git(t, dir, "commit", "-qm", "base")
	base := p1Git(t, dir, "rev-parse", "HEAD")
	ctx := context.Background()
	ws, err := gitx.NewRepo(dir).CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: "p8", Name: "s", BaseCommit: base, IsolatedSnapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.Cleanup(ctx) }()
	_, err = ws.ReadStaged(ctx, "a.go")
	if err == nil || errors.Is(err, gitx.ErrNotRegularFile) {
		t.Fatalf("ожидали ошибку, не ErrNotRegularFile: %v", err)
	}
}
