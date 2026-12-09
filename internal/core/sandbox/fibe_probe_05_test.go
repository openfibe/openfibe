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

// Чистая команда: каталог, результат и ошибка команды не меняются.
func TestProbeCleanRunKeepsDirAndErrors(t *testing.T) {
	w := filepath.Join(t.TempDir(), "wt")
	if err := os.Mkdir(w, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmdErr := errors.New("exit status 2")
	c, err := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				return proc.Result{ExitCode: 2, Stdout: []byte("out")}, cmdErr
			}
			return proc.Result{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Run(context.Background(), w, "true")
	if err != cmdErr {
		t.Fatalf("ошибка команды изменена: %v", err)
	}
	if errors.Is(err, sandbox.ErrTainted) {
		t.Fatal("чистая команда помечена заражённой")
	}
	if res.ExitCode != 2 || string(res.Stdout) != "out" {
		t.Fatalf("результат изменён: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(w, "a.txt")); err != nil {
		t.Fatalf("каталог тронут: %v", err)
	}
}

// Существующий .git не заражение, даже если команда переименовала его родителя.
func TestProbeRenamedParentOfExistingGitNotTainted(t *testing.T) {
	w := filepath.Join(t.TempDir(), "wt")
	if err := os.MkdirAll(filepath.Join(w, "sub", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w, "sub", ".git", "HEAD"), []byte("h"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				return proc.Result{}, os.Rename(filepath.Join(w, "sub"), filepath.Join(w, "moved"))
			}
			return proc.Result{}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Run(context.Background(), w, "true"); err != nil {
		t.Fatalf("существующий .git сочтён заражением или иная ошибка: %v", err)
	}
	if _, err := os.Stat(filepath.Join(w, "moved", ".git", "HEAD")); err != nil {
		t.Fatalf("каталог унесён в карантин: %v", err)
	}
}
