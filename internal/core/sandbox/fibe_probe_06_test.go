package sandbox_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Заражение при отменённом контексте: обе ошибки различимы, каталога нет.
func TestProbeTaintAfterCancelKeepsBothErrors(t *testing.T) {
	w := filepath.Join(t.TempDir(), "wt")
	if err := os.Mkdir(w, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c, err := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				if err := os.MkdirAll(filepath.Join(w, "d", ".git"), 0o755); err != nil {
					t.Error(err)
				}
				cancel()
				return proc.Result{ExitCode: -1}, context.Canceled
			}
			return proc.Result{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Run(ctx, w, "sleep", "9")
	if !errors.Is(err, sandbox.ErrTainted) {
		t.Fatalf("нет ErrTainted: %v", err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("потеряна отмена: %v", err)
	}
	if res.ExitCode != -1 {
		t.Fatalf("результат изменён: %+v", res)
	}
	if !strings.Contains(err.Error(), sandbox.ErrTainted.Error()) {
		t.Fatalf("текст заражения не в ошибке: %v", err)
	}
	if _, err := os.Lstat(w); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("каталог остался: %v", err)
	}
}
