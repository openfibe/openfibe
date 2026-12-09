package sandbox_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

func pbVols(args []string) []string {
	var v []string
	for i, a := range args {
		if a == "-v" && i+1 < len(args) {
			v = append(v, args[i+1])
		}
	}
	return v
}

// Запись .git в другом регистре — тоже ro-том, после тома рабочей копии и до тома кэша.
func TestProbeGitCaseInsensitiveOrder(t *testing.T) {
	w := t.TempDir()
	if err := os.MkdirAll(filepath.Join(w, "a", ".GIT"), 0o755); err != nil {
		t.Fatal(err)
	}
	var got []string
	c, err := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b", ModCache: "/m",
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				got = slices.Clone(args)
			}
			return proc.Result{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Run(context.Background(), w, "true"); err != nil {
		t.Fatal(err)
	}
	vols := pbVols(got)
	p := filepath.Join(w, "a", ".GIT")
	rw := slices.Index(vols, w+":"+w)
	ro := slices.Index(vols, p+":"+p+":ro")
	if rw < 0 || ro < rw {
		t.Fatalf("том .GIT: %v", vols)
	}
	for i, v := range vols {
		if strings.HasPrefix(v, "/m:") && i < ro {
			t.Fatalf("том кэша раньше тома .GIT: %v", vols)
		}
	}
}

// Символическая ссылка .git — ошибка с путём, рантайм не вызывается.
func TestProbeGitSymlinkRejected(t *testing.T) {
	w := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(w, ".git")); err != nil {
		t.Skip(err)
	}
	calls := 0
	c, _ := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		Exec: func(context.Context, string, ...string) (proc.Result, error) {
			calls++
			return proc.Result{}, nil
		}})
	_, err := c.Run(context.Background(), w, "true")
	if err == nil || !strings.Contains(err.Error(), filepath.Join(w, ".git")) {
		t.Fatalf("ожидалась ошибка с путём: %v", err)
	}
	if calls != 0 {
		t.Fatalf("рантайм вызван %d раз", calls)
	}
}
