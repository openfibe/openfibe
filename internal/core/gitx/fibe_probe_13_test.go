package gitx_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Путь копии занят обычным файлом: копия потеряна, пользователь не затронут.
func TestProbeWorkspacePathReplacedByFile(t *testing.T) {
	root, ws := wbSetup(t, false)
	if err := os.RemoveAll(ws.Path); err != nil {
		t.Fatal(err)
	}
	wbWrite(t, ws.Path, "не каталог\n")
	ctx := context.Background()
	_, err := ws.Diff(ctx)
	if !errors.Is(err, gitx.ErrWorkspaceLost) || !strings.Contains(err.Error(), ws.Path) {
		t.Fatalf("Diff: %v", err)
	}
	if _, err := ws.ChangesSince(ctx, ws.BaseCommit); !errors.Is(err, gitx.ErrWorkspaceLost) {
		t.Fatalf("ChangesSince: %v", err)
	}
	if _, err := ws.ReadStaged(ctx, "a.txt"); !errors.Is(err, gitx.ErrWorkspaceLost) {
		t.Fatalf("ReadStaged: %v", err)
	}
	wbUserUntouched(t, root)
}
