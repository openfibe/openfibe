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

// Если уборка сама убрала обёртку (пусть и вернув ошибку), в тексте ошибки нет «остаток карантина»;
// уборка вызвана один раз с путём обёртки, результат команды сохранён.
func TestProbeCleanupErrorAloneIsHarmless(t *testing.T) {
	base := t.TempDir()
	w := filepath.Join(base, "wt")
	if err := os.Mkdir(w, 0o755); err != nil {
		t.Fatal(err)
	}
	var calls []string
	c, err := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		RemoveQuarantine: func(h string) error {
			calls = append(calls, h)
			_ = os.RemoveAll(h)
			return errors.New("ложная ошибка уборки")
		},
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				if e := os.MkdirAll(filepath.Join(w, "n", ".git"), 0o755); e != nil {
					t.Error(e)
				}
			}
			return proc.Result{ExitCode: 3}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Run(context.Background(), w, "true")
	if !errors.Is(err, sandbox.ErrTainted) {
		t.Fatalf("нужна ошибка заражения: %v", err)
	}
	if res.ExitCode != 3 {
		t.Fatalf("результат команды изменён: %+v", res)
	}
	if strings.Contains(err.Error(), "quarantine leftover") || strings.Contains(err.Error(), "ложная ошибка") {
		t.Fatalf("лишнее в ошибке: %v", err)
	}
	if len(calls) != 1 || !strings.HasPrefix(calls[0], w+".tainted-") {
		t.Fatalf("уборка должна вызваться один раз с путём обёртки: %v", calls)
	}
	if m, _ := filepath.Glob(w + ".tainted-*"); len(m) != 0 {
		t.Fatalf("обёртка осталась: %v", m)
	}
}
