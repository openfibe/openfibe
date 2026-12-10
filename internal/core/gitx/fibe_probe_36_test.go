package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: CheckFibeDir не придирается к соседним именам и чужим ссылкам.

func p36Git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func p36Repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	p36Git(t, dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestProbe36CheckFibeDirIgnoresUnrelatedLinks(t *testing.T) {
	for _, link := range []string{".fibex", "other/.fibe", "dir/.fibe.txt"} {
		t.Run(link, func(t *testing.T) {
			victim := t.TempDir()
			dir := p36Repo(t)
			full := filepath.Join(dir, link)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(victim, full); err != nil {
				t.Fatal(err)
			}
			// настоящий каталог .fibe на диске
			if err := os.MkdirAll(filepath.Join(dir, ".fibe", "wt"), 0o755); err != nil {
				t.Fatal(err)
			}
			p36Git(t, dir, "add", "-A", "-f", "--", ".", ":!.fibe")
			p36Git(t, dir, "commit", "-qm", "c")
			if err := gitx.NewRepo(dir).CheckFibeDir(context.Background()); err != nil {
				t.Errorf("ожидали nil, получили %v", err)
			}
		})
	}
}

func TestProbe36CheckFibeDirSubdirVersusRoot(t *testing.T) {
	victim := t.TempDir()
	dir := p36Repo(t)
	if err := os.MkdirAll(filepath.Join(dir, "Sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Sub", "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(dir, ".fibe")); err != nil {
		t.Fatal(err)
	}
	p36Git(t, dir, "add", "-A", "-f")
	p36Git(t, dir, "commit", "-qm", "c")
	// у Sub нет своего .fibe на диске — ссылка корня к нему не относится
	if err := gitx.NewRepo(filepath.Join(dir, "Sub")).CheckFibeDir(context.Background()); err != nil {
		t.Errorf("из подкаталога без .fibe: %v", err)
	}
	err := gitx.NewRepo(dir).CheckFibeDir(context.Background())
	if err == nil || !strings.Contains(err.Error(), "repository tracks symbolic link") || !strings.Contains(err.Error(), ".fibe") {
		t.Errorf("из корня: ожидали отказ про ссылку, получили %v", err)
	}
}
