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

func fp32Git(t *testing.T, dir string, args ...string) string {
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

// Зонд: фильтр без clean и process (только smudge) — не фильтр, отказа нет.
func TestProbeSmudgeOnlyFilterIsNotRefused(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	fp32Git(t, dir, "init", "-q", "-b", "main")
	for p, b := range map[string]string{".gitattributes": "*.dat filter=sm\n", "x.go": "package x\n"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fp32Git(t, dir, "add", "-A")
	fp32Git(t, dir, "commit", "-qm", "base")
	fp32Git(t, dir, "config", "filter.sm.smudge", "cat")
	base := fp32Git(t, dir, "rev-parse", "HEAD")
	ws, err := gitx.NewRepo(dir).CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "t", Name: "c", BaseCommit: base, IsolatedSnapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Path, "n.dat"), []byte("plain\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatalf("неожиданный отказ: %v", err)
	}
	if !strings.Contains(d.Patch, "+plain") {
		t.Errorf("патч:\n%s", d.Patch)
	}
}
