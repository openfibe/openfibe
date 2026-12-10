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

func fp35Git(t *testing.T, dir string, args ...string) string {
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

// Зонд: имя фильтра сравнивается целиком и с учётом регистра: фильтры «up» и
// «my.up» не совпадают с настройками filter.My.up.clean и filter.upper.clean.
func TestProbeFilterNameMatchedExactly(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	fp35Git(t, dir, "init", "-q", "-b", "main")
	for p, b := range map[string]string{".gitattributes": "*.dat filter=up\n*.txt filter=my.up\n", "x.go": "package x\n"} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fp35Git(t, dir, "add", "-A")
	fp35Git(t, dir, "commit", "-qm", "base")
	fp35Git(t, dir, "config", "filter.My.up.clean", "cat")
	fp35Git(t, dir, "config", "filter.upper.clean", "cat")
	base := fp35Git(t, dir, "rev-parse", "HEAD")
	ws, err := gitx.NewRepo(dir).CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "t", Name: "c", BaseCommit: base, IsolatedSnapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range map[string]string{"n.dat": "one\n", "n.txt": "two\n"} {
		if err := os.WriteFile(filepath.Join(ws.Path, p), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatalf("неожиданный отказ: %v", err)
	}
	if !strings.Contains(d.Patch, "+one") || !strings.Contains(d.Patch, "+two") {
		t.Errorf("патч:\n%s", d.Patch)
	}
}
