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

func pbGit(t *testing.T, dir string, args ...string) string {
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

func pbWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Зонд: новый файл под .gitignore, добавленный победителем через add -f,
// попадает в ветку; дерево ветки равно дереву копии победителя.
func TestProbeResultBranchKeepsForcedIgnoredFile(t *testing.T) {
	for _, isolated := range []bool{false, true} {
		dir := t.TempDir()
		pbGit(t, dir, "init", "-q", "-b", "main")
		pbWrite(t, filepath.Join(dir, ".gitignore"), "*.gen\n")
		pbWrite(t, filepath.Join(dir, "x.go"), "package x\n")
		pbGit(t, dir, "add", "-f", ".")
		pbGit(t, dir, "commit", "-qm", "base")
		base := pbGit(t, dir, "rev-parse", "HEAD")
		repo := gitx.NewRepo(dir)
		ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "t", Name: "w", BaseCommit: base, IsolatedSnapshot: isolated})
		if err != nil {
			t.Fatal(err)
		}
		pbWrite(t, filepath.Join(ws.Path, "new.gen"), "forced\n")
		pbWrite(t, filepath.Join(ws.Path, "x.go"), "package x\n\nvar a = 1\n")
		pbGit(t, ws.Path, "add", "-f", "new.gen")
		d, err := ws.Diff(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		want := pbGit(t, ws.Path, "write-tree")
		br, _, err := repo.CreateResultBranch(context.Background(), gitx.ResultBranchOptions{TaskID: "t", BaseCommit: base, FrozenBase: base, WinnerPatch: d.Patch, CommitMsg: "w"})
		if err != nil {
			t.Fatalf("isolated=%v: %v", isolated, err)
		}
		if got := pbGit(t, dir, "rev-parse", br+"^{tree}"); got != want {
			t.Fatalf("isolated=%v: дерево ветки %s, ждали %s", isolated, got, want)
		}
	}
}
