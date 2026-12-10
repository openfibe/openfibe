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

func pdGit(t *testing.T, dir string, args ...string) string {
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

// Зонд: настройки, скрывающие подмодули, не прячут сдвиг подмодуля
// ни в патче, ни в перечне изменений.
func TestProbeDiffShowsSubmoduleShiftDespiteIgnoreSettings(t *testing.T) {
	const s1, s2 = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	dir := t.TempDir()
	pdGit(t, dir, "init", "-q", "-b", "main")
	for p, b := range map[string]string{
		".gitmodules": "[submodule \"lib\"]\n\tpath = lib\n\turl = ./lib\n\tignore = all\n",
		"x.go":        "package x\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, p), []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pdGit(t, dir, "add", ".")
	pdGit(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+s1+",lib")
	pdGit(t, dir, "commit", "-qm", "base")
	pdGit(t, dir, "config", "diff.submodule", "log")
	pdGit(t, dir, "config", "diff.ignoreSubmodules", "all")
	base := pdGit(t, dir, "rev-parse", "HEAD")

	repo := gitx.NewRepo(dir)
	ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{TaskID: "t", Name: "c", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	pdGit(t, ws.Path, "update-index", "--cacheinfo", "160000,"+s2+",lib")
	d, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Patch, s2) || !strings.Contains(d.Patch, "Subproject commit") {
		t.Fatalf("сдвиг подмодуля не в патче:\n%s", d.Patch)
	}
	ch, err := ws.ChangesSince(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(ch.Modified, ","), "lib") {
		t.Fatalf("lib нет в Modified: %+v", ch)
	}
}
