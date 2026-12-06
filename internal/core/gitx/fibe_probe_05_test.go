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

func cfRepo(t *testing.T) (*gitx.Repo, string, string) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "repo")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	g := func(args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = root
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	g("init", "-q")
	g("config", "user.email", "t@t")
	g("config", "user.name", "t")
	_ = os.WriteFile(filepath.Join(root, "a.txt"), []byte("a\n"), 0o644)
	g("add", "-A")
	g("commit", "-qm", "init")
	return gitx.NewRepo(root), g("rev-parse", "HEAD"), base
}

// Путь, выходящий за корень только после Clean, отвергается до любой записи.
func TestProbeCommitFilesEscapeAfterClean(t *testing.T) {
	repo, parent, base := cfRepo(t)
	_, _, err := repo.CommitFiles(context.Background(), gitx.CommitFilesOptions{
		TaskID: "esc", Name: "n", Parent: parent, Message: "m",
		Files: map[string][]byte{"ok_test.go": []byte("package x\n"), "sub/../../escaped.txt": []byte("x")},
	})
	if err == nil {
		t.Fatal("ожидали ошибку для пути, выходящего за корень")
	}
	for _, p := range []string{filepath.Join(base, "escaped.txt"), filepath.Join(repo.Root, "escaped.txt"), filepath.Join(repo.Root, "ok_test.go")} {
		if _, e := os.Stat(p); e == nil {
			t.Fatalf("файл %s не должен быть записан", p)
		}
	}
	if ents, _ := os.ReadDir(filepath.Join(repo.Root, ".fibe", "wt")); len(ents) != 0 {
		t.Fatalf("остались рабочие копии: %v", ents)
	}
}
