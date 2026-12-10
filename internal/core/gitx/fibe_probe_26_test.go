package gitx_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: испорченный индекс (лечимый отказ) при закрытой базе объектов
// пользователя — сбой машины, а не вина кандидата.
func TestProbeHealableFailureWithClosedUserObjects(t *testing.T) {
	root, ws := wbSetup(t, false)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	dfBreak()["мусор и index.lock"](t, dfGitDir(t, ws))
	dfCloseObjects(t, filepath.Join(root, ".git"))
	_, err := ws.Diff(context.Background())
	if err == nil || errors.Is(err, gitx.ErrDiffFailed) {
		t.Fatalf("ожидали общую ошибку без ErrDiffFailed, получили %v", err)
	}
}
