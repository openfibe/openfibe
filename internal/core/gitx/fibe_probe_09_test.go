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

func q9Git(t *testing.T, dir, stdin string, args ...string) string {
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

func q9Repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	q9Git(t, dir, "", "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	q9Git(t, dir, "", "add", "a.txt")
	q9Git(t, dir, "", "commit", "-qm", "base")
	return dir
}

func q9Index(t *testing.T, dir, mode, path string) {
	t.Helper()
	sha := q9Git(t, dir, "x", "hash-object", "-w", "--stdin")
	q9Git(t, dir, "", "update-index", "--add", "--cacheinfo", mode+","+sha+","+path)
}

// Каталог запуска: имя кончается пробелом и содержит не-ASCII — приставка не должна обрезаться.
func TestProbeTracksFibeConfigPrefixTrailingSpace(t *testing.T) {
	dir := q9Repo(t)
	sub := "sub dir é "
	if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
		t.Fatal(err)
	}
	q9Index(t, dir, "100644", sub+"/.fibe/profiles.yaml")
	got, err := gitx.NewRepo(filepath.Join(dir, sub)).TracksFibeConfig(context.Background())
	if err != nil || !got {
		t.Fatalf("TracksFibeConfig = %v, %v; ожидали true", got, err)
	}
}
