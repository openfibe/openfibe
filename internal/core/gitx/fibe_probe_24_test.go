package gitx_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: ChangesSince при пустом репозитории внутри копии — ErrDiffFailed.
func TestProbeChangesSinceNestedRepoFailed(t *testing.T) {
	_, ws := wbSetup(t, false)
	xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
	_, err := ws.ChangesSince(context.Background(), ws.BaseCommit)
	if !errors.Is(err, gitx.ErrDiffFailed) {
		t.Fatalf("ожидали ErrDiffFailed, получили %v", err)
	}
	if !strings.Contains(err.Error(), "sub/") {
		t.Fatalf("в тексте нет sub/: %v", err)
	}
}

// Зонд: отменённый контекст не даёт ErrDiffFailed даже при испорченной копии.
func TestProbeCancelledNotDiffFailed(t *testing.T) {
	for _, isolated := range []bool{false, true} {
		_, ws := wbSetup(t, isolated)
		xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
		wbWrite(t, filepath.Join(xfGit(t, ws.Path, "rev-parse", "--absolute-git-dir"), "index.lock"), "")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := ws.Diff(ctx)
		if err == nil || errors.Is(err, gitx.ErrDiffFailed) || errors.Is(err, gitx.ErrWorkspaceLost) {
			t.Fatalf("isolated=%v: %v", isolated, err)
		}
	}
}

// Зонд: повторные Diff после лечения индекса дают одинаковый патч.
func TestProbeDiffRepeatableAfterHeal(t *testing.T) {
	for _, isolated := range []bool{false, true} {
		_, ws := wbSetup(t, isolated)
		wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
		dir := xfGit(t, ws.Path, "rev-parse", "--absolute-git-dir")
		wbWrite(t, filepath.Join(dir, "index"), "мусор")
		wbWrite(t, filepath.Join(dir, "index.lock"), "")
		d1, err := ws.Diff(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		d2, err := ws.Diff(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if d1.Patch != d2.Patch || !strings.Contains(d1.Patch, "+правка кандидата") {
			t.Fatalf("патчи различаются или пусты:\n%s\n---\n%s", d1.Patch, d2.Patch)
		}
	}
}
