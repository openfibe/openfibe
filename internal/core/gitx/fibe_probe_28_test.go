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

func paGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func paWrite(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// Зонд: изолированный снимок — дерево равно базовому, патч нетронутого пуст,
// истории и будущих файлов в базе объектов нет.
func TestProbeSnapshotTreeEqualsBaseNoHistory(t *testing.T) {
	dir := t.TempDir()
	paGit(t, dir, "init", "-q", "-b", "main")
	paWrite(t, filepath.Join(dir, ".gitignore"), "*.gen\n", 0o644)
	paWrite(t, filepath.Join(dir, "x.go"), "package x\n", 0o644)
	paWrite(t, filepath.Join(dir, "t.gen"), "gen\n", 0o644)
	paWrite(t, filepath.Join(dir, "crlf.txt"), "a\r\nb\r\n", 0o644)
	paWrite(t, filepath.Join(dir, "run.sh"), "true\n", 0o755)
	if err := os.Symlink("x.go", filepath.Join(dir, "ln")); err != nil {
		t.Fatal(err)
	}
	paGit(t, dir, "add", "-f", ".")
	paGit(t, dir, "commit", "-qm", "base")
	base := paGit(t, dir, "rev-parse", "HEAD")
	paWrite(t, filepath.Join(dir, "future.txt"), "future-secret\n", 0o644)
	paGit(t, dir, "add", "-f", ".")
	paGit(t, dir, "commit", "-qm", "next")
	future := paGit(t, dir, "rev-parse", "HEAD")
	futureBlob := paGit(t, dir, "rev-parse", "HEAD:future.txt")

	repo := gitx.NewRepo(dir)
	ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "t", Name: "c1", BaseCommit: base, IsolatedSnapshot: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := paGit(t, ws.Path, "rev-parse", "HEAD^{tree}"), paGit(t, dir, "rev-parse", base+"^{tree}"); got != want {
		t.Fatalf("дерево снимка %s, ждали %s", got, want)
	}
	if n := paGit(t, ws.Path, "rev-list", "--count", "HEAD"); n != "1" {
		t.Fatalf("коммитов %s", n)
	}
	d, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(d.Patch) != "" {
		t.Fatalf("патч нетронутого снимка не пуст:\n%s", d.Patch)
	}
	for _, obj := range []string{base, future, futureBlob} {
		cmd := exec.Command("git", "cat-file", "-e", obj)
		cmd.Dir = ws.Path
		if cmd.Run() == nil {
			t.Fatalf("в снимке есть лишний объект %s", obj)
		}
	}
}
