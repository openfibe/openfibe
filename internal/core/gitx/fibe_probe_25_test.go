package gitx_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: потерянная копия (снимок с чужим репозиторием и index.lock) —
// ErrWorkspaceLost, но не ErrDiffFailed.
func TestProbeLostSnapshotNotDiffFailed(t *testing.T) {
	_, ws := wbSetup(t, true)
	if err := os.RemoveAll(filepath.Join(ws.Path, ".git")); err != nil {
		t.Fatal(err)
	}
	xfGit(t, ws.Path, "init", "-q", "-b", "main")
	wbWrite(t, filepath.Join(ws.Path, ".git", "index.lock"), "")
	_, err := ws.Diff(context.Background())
	if !errors.Is(err, gitx.ErrWorkspaceLost) || errors.Is(err, gitx.ErrDiffFailed) {
		t.Fatalf("got %v", err)
	}
}

// Зонд: удалён каталог связанной копии — не ErrDiffFailed ни в Diff, ни в ChangesSince.
func TestProbeRemovedWorkspaceNotDiffFailed(t *testing.T) {
	_, ws := wbSetup(t, false)
	if err := os.RemoveAll(ws.Path); err != nil {
		t.Fatal(err)
	}
	_, err := ws.Diff(context.Background())
	if err == nil || errors.Is(err, gitx.ErrDiffFailed) {
		t.Fatalf("got %v", err)
	}
	_, err = ws.ChangesSince(context.Background(), ws.BaseCommit)
	if err == nil || errors.Is(err, gitx.ErrDiffFailed) {
		t.Fatalf("ChangesSince: %v", err)
	}
}
