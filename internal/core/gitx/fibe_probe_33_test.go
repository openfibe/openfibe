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

func fp33Git(t *testing.T, dir string, args ...string) string {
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

// Зонд: удаление файла под фильтром отказа не даёт, а новый файл под тем же
// фильтром — даёт.
func TestProbeDeletedFilteredFileNotRefused(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	fp33Git(t, dir, "init", "-q", "-b", "main")
	for p, b := range map[string]string{".gitattributes": "*.dat filter=up\n", "old.dat": "one\n", "x.go": "package x\n"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fp33Git(t, dir, "add", "-A")
	fp33Git(t, dir, "commit", "-qm", "base")
	fp33Git(t, dir, "config", "filter.up.clean", "cat")
	base := fp33Git(t, dir, "rev-parse", "HEAD")
	ws, err := gitx.NewRepo(dir).CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "t", Name: "c", BaseCommit: base, IsolatedSnapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(ws.Path, "old.dat")); err != nil {
		t.Fatal(err)
	}
	d, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatalf("удаление файла под фильтром не должно давать отказ: %v", err)
	}
	if !strings.Contains(d.Patch, "-one") {
		t.Errorf("патч:\n%s", d.Patch)
	}
	if err := os.WriteFile(filepath.Join(ws.Path, "new.dat"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Diff(context.Background()); !errors.Is(err, gitx.ErrDiffFailed) {
		t.Fatalf("ожидали отказ для нового файла под фильтром, получили %v", err)
	}
}
