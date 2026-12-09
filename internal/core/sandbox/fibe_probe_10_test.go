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

// Встроенная уборка: глубоко вложенные каталоги с правами 0 удаляются,
// симлинк на каталог снаружи не задет (ни права, ни содержимое).
func TestProbeBuiltinCleanupDeepLockedAndSymlink(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root")
	}
	base := t.TempDir()
	w := filepath.Join(base, "wt")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{w, outside} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(outside, "k"), []byte("k"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outside, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outside, 0o755) })
	c, err := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				deep := filepath.Join(w, "a", "b", "c", ".git")
				if e := os.MkdirAll(deep, 0o755); e != nil {
					t.Error(e)
				}
				_ = os.WriteFile(filepath.Join(deep, "config"), []byte("x"), 0o444)
				_ = os.Symlink(outside, filepath.Join(w, "a", "link"))
				for _, p := range []string{deep, filepath.Join(w, "a", "b", "c"), filepath.Join(w, "a", "b"), filepath.Join(w, "a")} {
					_ = os.Chmod(p, 0)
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
	if m, _ := filepath.Glob(w + ".tainted-*"); len(m) != 0 {
		t.Fatalf("карантин не убран: %v", m)
	}
	if strings.Contains(err.Error(), "quarantine leftover") {
		t.Fatalf("остатка нет: %v", err)
	}
	fi, e := os.Lstat(outside)
	if e != nil || fi.Mode().Perm() != 0o500 {
		t.Fatalf("права внешнего каталога тронуты: %v %v", fi, e)
	}
	if _, e := os.Stat(filepath.Join(outside, "k")); e != nil {
		t.Fatalf("внешний файл удалён: %v", e)
	}
}
