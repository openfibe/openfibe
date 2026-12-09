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

func probe15Git(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@local", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func probe15Repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	probe15Git(t, dir, "", "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	probe15Git(t, dir, "", "add", "a.txt")
	probe15Git(t, dir, "", "commit", "-qm", "base")
	return dir
}

func probe15Index(t *testing.T, dir, path string) {
	t.Helper()
	sha := probe15Git(t, dir, "x", "hash-object", "-w", "--stdin")
	probe15Git(t, dir, "", "update-index", "--add", "--cacheinfo", "100644,"+sha+","+path)
}

// Файл закоммичен, но удалён из рабочего дерева: git всё равно его отслеживает.
func TestProbeTracksFibeConfigDeletedFromWorktree(t *testing.T) {
	dir := probe15Repo(t)
	probe15Index(t, dir, ".fibe/profiles.yaml")
	probe15Git(t, dir, "", "commit", "-qm", "cfg")
	if err := os.RemoveAll(filepath.Join(dir, ".fibe")); err != nil {
		t.Fatal(err)
	}
	got, err := gitx.NewRepo(dir).TracksFibeConfig(context.Background())
	if err != nil || !got {
		t.Fatalf("got %v, %v; ожидали true", got, err)
	}
}

// Соседи по имени и необычные пути в .fibe не считаются конфигом.
func TestProbeTracksFibeConfigNeighbours(t *testing.T) {
	dir := probe15Repo(t)
	for _, p := range []string{".fibe/profiles.yaml.bak", ".fibe/profiles.yaml/x", ".fibe/пробел name.yaml", ".fibex/profiles.yaml", ".fib/profiles.yaml"} {
		probe15Index(t, dir, p)
	}
	got, err := gitx.NewRepo(dir).TracksFibeConfig(context.Background())
	if err != nil || got {
		t.Fatalf("got %v, %v; ожидали false", got, err)
	}
}

// Отменённый контекст — ошибка, а не молчаливое «не отслеживается».
func TestProbeTracksFibeConfigCancelled(t *testing.T) {
	dir := probe15Repo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := gitx.NewRepo(dir).TracksFibeConfig(ctx)
	if err == nil || got {
		t.Fatalf("got %v, %v; ожидали ошибку и false", got, err)
	}
}
