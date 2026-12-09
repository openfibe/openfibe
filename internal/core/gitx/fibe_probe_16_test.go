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

func q16Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@local", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("x")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func q16Repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	q16Git(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	q16Git(t, dir, "add", "a.txt")
	q16Git(t, dir, "commit", "-qm", "base")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func q16Index(t *testing.T, dir, mode, path string) {
	t.Helper()
	sha := q16Git(t, dir, "hash-object", "-w", "--stdin")
	if mode == "160000" {
		sha = q16Git(t, dir, "rev-parse", "HEAD")
	}
	q16Git(t, dir, "update-index", "--add", "--cacheinfo", mode+","+sha+","+path)
}

// Из подкаталога чужие пути той же и другой глубины конфигом не считаются.
func TestProbeTracksFibeConfigSubdirNeighbours(t *testing.T) {
	dir := q16Repo(t)
	for _, p := range []string{
		"sub/.fibe-old/profiles.yaml", "sub/x/.fibe/profiles.yaml",
		"sub/.fibe/notes.md", "other/.fibe/profiles.yaml", ".fibe", "sub/.fibe/a/profiles.yaml",
	} {
		q16Index(t, dir, "100644", p)
	}
	got, err := gitx.NewRepo(filepath.Join(dir, "sub")).TracksFibeConfig(context.Background())
	if err != nil || got {
		t.Fatalf("TracksFibeConfig = %v, %v; ожидали false", got, err)
	}
}

// Из подкаталога: ссылка, подмодуль и другой регистр на глубине приставки — конфиг.
func TestProbeTracksFibeConfigSubdirKinds(t *testing.T) {
	for _, tc := range []struct{ name, mode, path string }{
		{"ссылка-каталог", "120000", "sub/.fibe"},
		{"подмодуль", "160000", "sub/.fibe"},
		{"ссылка-файл", "120000", "sub/.fibe/profiles.yaml"},
		{"регистр", "100644", "sub/.FIBE/PROFILES.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := q16Repo(t)
			q16Index(t, dir, tc.mode, tc.path)
			got, err := gitx.NewRepo(filepath.Join(dir, "sub")).TracksFibeConfig(context.Background())
			if err != nil || !got {
				t.Fatalf("TracksFibeConfig = %v, %v; ожидали true", got, err)
			}
		})
	}
}
