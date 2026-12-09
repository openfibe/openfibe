package sandbox_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Каталог без права чтения, созданный командой, — заражение (обход завершился ошибкой).
func TestProbeUnreadableDirAfterRunTaints(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root читает любой каталог")
	}
	base := t.TempDir()
	w := filepath.Join(base, "wt")
	if err := os.Mkdir(w, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(base, func(p string, d os.DirEntry, _ error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	c, err := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				p := filepath.Join(w, "locked")
				if err := os.Mkdir(p, 0o755); err != nil {
					t.Error(err)
				}
				if err := os.Chmod(p, 0); err != nil {
					t.Error(err)
				}
			}
			return proc.Result{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Run(context.Background(), w, "true")
	if !errors.Is(err, sandbox.ErrTainted) {
		t.Fatalf("нужна ошибка заражения: %v", err)
	}
	if _, err := os.Lstat(w); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("каталог остался на прежнем пути: %v", err)
	}
}
