package gitx_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func fp34Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// Зонд: фильтр, заданный только через process, отказывает; путь с пробелом
// и не-ASCII символами и имя фильтра есть в сообщении.
func TestProbeProcessFilterRefusesOddPath(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	fp34Git(t, dir, "init", "-q", "-b", "main")
	for p, b := range map[string]string{".gitattributes": "*.dat filter=lfsish\n", "x.go": "package x\n"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fp34Git(t, dir, "add", "-A")
	fp34Git(t, dir, "commit", "-qm", "base")
	fp34Git(t, dir, "config", "filter.lfsish.process", "cat")
	base := fp34Git(t, dir, "rev-parse", "HEAD")
	ws, err := gitx.NewRepo(dir).CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "t", Name: "c", BaseCommit: base, IsolatedSnapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	odd := filepath.Join(ws.Path, "dir with space")
	if err := os.MkdirAll(odd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(odd, "ü n.dat"), []byte("secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = ws.Diff(context.Background())
	if !errors.Is(err, gitx.ErrDiffFailed) {
		t.Fatalf("ожидали ErrDiffFailed, получили %v", err)
	}
	for _, want := range []string{"dir with space/ü n.dat", `"lfsish"`, "not supported in an isolated snapshot"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("в ошибке нет %q: %v", want, err)
		}
	}
}
