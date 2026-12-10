package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: имя подкаталога с пробелом на конце и с юникодом не ломает разбор
// rev-parse/ls-files: ссылка .fibe/wt в таком подкаталоге всё равно находится.

func TestProbe37CheckFibeDirTrailingSpaceAndUnicodeDir(t *testing.T) {
	for _, sub := range []string{"Sub ", "папка", "a b"} {
		t.Run(sub, func(t *testing.T) {
			victim := t.TempDir()
			dir := t.TempDir()
			run := func(args ...string) {
				cmd := exec.Command("git", args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
					"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			run("init", "-q")
			full := filepath.Join(dir, sub, ".fibe", "wt")
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, sub, "a.go"), []byte("package a\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(victim, full); err != nil {
				t.Fatal(err)
			}
			run("add", "-A", "-f")
			run("commit", "-qm", "c")
			err := gitx.NewRepo(filepath.Join(dir, sub)).CheckFibeDir(context.Background())
			if err == nil {
				t.Error("ожидали отказ: ссылка .fibe/wt отслеживается")
			}
		})
	}
}
