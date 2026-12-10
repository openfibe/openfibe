package gitx_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: пробная запись не оставляет следа — после починки машины тот же
// Diff проходит, а повторный отказ индекса снова лечится.
func TestProbeDiffRecoversAfterMachineFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	root, ws := wbSetup(t, false)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	objects := filepath.Join(root, ".git", "objects")
	set := func(mode fs.FileMode) {
		_ = filepath.WalkDir(objects, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				return os.Chmod(p, mode)
			}
			return nil
		})
	}
	set(0o555)
	t.Cleanup(func() { set(0o755) })
	if _, err := ws.Diff(context.Background()); err == nil || errors.Is(err, gitx.ErrDiffFailed) {
		t.Fatalf("ожидали общую ошибку, получили %v", err)
	}
	set(0o755)
	wbWantOwnDiff(t, ws)
	dfBreak()["мусор в index"](t, dfGitDir(t, ws))
	wbWantOwnDiff(t, ws)
}
