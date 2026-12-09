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

// Карантин создать нельзя (родитель только для чтения): ошибка называет причину и оставшуюся копию,
// сохраняет ошибку команды, уборка не вызывается, пустых обёрток нет.
func TestProbeNoQuarantineMessage(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root")
	}
	base := t.TempDir()
	parent := filepath.Join(base, "p")
	w := filepath.Join(parent, "wt")
	if err := os.MkdirAll(w, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })
	called := false
	errCmd := errors.New("команда упала")
	c, err := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		RemoveQuarantine: func(string) error { called = true; return nil },
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				if e := os.MkdirAll(filepath.Join(w, "n", ".git"), 0o755); e != nil {
					t.Error(e)
				}
				_ = os.Chmod(parent, 0o555)
				return proc.Result{ExitCode: 1}, errCmd
			}
			return proc.Result{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Run(context.Background(), w, "true")
	if !errors.Is(err, sandbox.ErrTainted) || !errors.Is(err, errCmd) || res.ExitCode != 1 {
		t.Fatalf("нужны обе ошибки и результат: %v %+v", err, res)
	}
	if !strings.Contains(err.Error(), "карантин не создан: ") || !strings.Contains(err.Error(), "заражённая копия осталась: "+w) {
		t.Fatalf("текст ошибки: %v", err)
	}
	if strings.Contains(err.Error(), "остаток карантина") {
		t.Fatalf("лишнее упоминание остатка: %v", err)
	}
	if called {
		t.Fatal("уборка вызвана без обёртки")
	}
	if _, e := os.Stat(filepath.Join(w, "n", ".git")); e != nil {
		t.Fatalf("копия тронута: %v", e)
	}
	_ = os.Chmod(parent, 0o755)
	if m, _ := filepath.Glob(w + ".tainted-*"); len(m) != 0 {
		t.Fatalf("обёртки остались: %v", m)
	}
}
