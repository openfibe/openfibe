package sandbox_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Обёртка и её .git создаются с правами 0700, имя обёртки — <dir>.tainted-<16 hex>;
// корень копии без каких-либо прав всё равно переносится.
func TestProbeHolderModesAndNameWithLockedRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root")
	}
	base := t.TempDir()
	w := filepath.Join(base, "wt")
	if err := os.Mkdir(w, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, _ error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	c, err := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		RemoveQuarantine: func(string) error { return errors.New("отказ") },
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				if e := os.MkdirAll(filepath.Join(w, "n", ".git"), 0o755); e != nil {
					t.Error(e)
				}
				if e := os.Chmod(w, 0); e != nil {
					t.Error(e)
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
	m, _ := filepath.Glob(w + ".tainted-*")
	if len(m) != 1 {
		t.Fatalf("нужна одна обёртка: %v", m)
	}
	suffix := strings.TrimPrefix(m[0], w+".tainted-")
	if len(suffix) != 16 || strings.Trim(suffix, "0123456789abcdef") != "" {
		t.Fatalf("суффикс не 16 hex: %q", suffix)
	}
	for _, p := range []string{m[0], filepath.Join(m[0], ".git")} {
		fi, e := os.Lstat(p)
		if e != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%s: права %v, %v (нужны 0700)", p, fi, e)
		}
	}
	if _, e := os.Lstat(filepath.Join(m[0], ".git", "wt")); e != nil {
		t.Fatalf("нет .git/wt: %v", e)
	}
}
