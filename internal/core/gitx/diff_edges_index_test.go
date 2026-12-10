package gitx_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Замороженные тесты change'а diff-git-edges (ревью 9930097): ссылка на месте
// index, закрытая часть базы объектов, причина сбоя машины в ошибке.

// deLinkIndex ставит на место index копии ссылку на target.
func deLinkIndex(t *testing.T, ws *gitx.Workspace, target string) (gitDir string) {
	t.Helper()
	gitDir = dfGitDir(t, ws)
	index := filepath.Join(gitDir, "index")
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, index); err != nil {
		t.Fatal(err)
	}
	return gitDir
}

func deRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Сценарий «Ссылка на индекс пользователя».
func TestDiffIndexLinkedToUserIndex(t *testing.T) {
	for kind, isolated := range dfKinds {
		t.Run(kind, func(t *testing.T) {
			root, ws := wbSetup(t, isolated)
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			user := filepath.Join(root, ".git", "index")
			before := deRead(t, user)
			wbWrite(t, filepath.Join(deLinkIndex(t, ws, user), "index.lock"), "")
			wbWantOwnDiff(t, ws)
			if !bytes.Equal(before, deRead(t, user)) {
				t.Fatal("индекс пользователя изменён")
			}
			wbUserUntouched(t, root)
		})
	}
}

// Сценарий «Ссылкой подменён весь служебный каталог».
func TestDiffGitDirLinkKeepsForeignDir(t *testing.T) {
	_, ws := wbSetup(t, false)
	gitDir := dfGitDir(t, ws)
	foreign := t.TempDir()
	wbWrite(t, filepath.Join(foreign, "HEAD"), "ref: refs/heads/main\n")
	wbWrite(t, filepath.Join(foreign, "index.lock"), "занято\n")
	if err := os.Symlink("HEAD", filepath.Join(foreign, "index")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(gitDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreign, gitDir); err != nil {
		t.Fatal(err)
	}
	wbWantLost(t, ws)
	for _, name := range []string{"index", "index.lock"} {
		if _, err := os.Lstat(filepath.Join(foreign, name)); err != nil {
			t.Fatalf("посторонний каталог изменён: %v", err)
		}
	}
}

// Сценарий «Ссылку нельзя убрать».
func TestDiffIndexLinkNotRemovable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	for kind, isolated := range dfKinds {
		t.Run(kind, func(t *testing.T) {
			_, ws := wbSetup(t, isolated)
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			foreign := filepath.Join(t.TempDir(), "важное.txt")
			wbWrite(t, foreign, "текст пользователя\n")
			gitDir := deLinkIndex(t, ws, foreign)
			if err := os.Chmod(gitDir, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(gitDir, 0o755) })
			dfWantFailed(t, ws, "index")
			if got := string(deRead(t, foreign)); got != "текст пользователя\n" {
				t.Fatalf("посторонний файл изменён: %q", got)
			}
		})
	}
}

// deWantMachine — общая ошибка, в тексте которой есть все части texts.
func deWantMachine(t *testing.T, ws *gitx.Workspace, texts ...string) {
	t.Helper()
	d, err := ws.Diff(context.Background())
	if err == nil || errors.Is(err, gitx.ErrDiffFailed) || errors.Is(err, gitx.ErrWorkspaceLost) {
		t.Fatalf("ожидали общую ошибку, получили %v; патч:\n%s", err, d.Patch)
	}
	for _, text := range texts {
		if !strings.Contains(err.Error(), text) {
			t.Fatalf("в ошибке нет %q: %v", text, err)
		}
	}
}

// Сценарий «Закрыта часть каталогов базы»: случайная пробная запись прошла бы.
func TestDiffPartlyClosedUserObjects(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	root, ws := wbSetup(t, false)
	file := filepath.Join(ws.Path, "a.txt")
	wbWrite(t, file, "a\nправка кандидата\n")
	objects := xfGit(t, root, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	shard := filepath.Join(objects, xfGit(t, root, "hash-object", file)[:2])
	if err := os.MkdirAll(shard, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shard, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shard, 0o755) })
	deWantMachine(t, ws, objects, "repository cannot store git objects")
}

// Сценарий «Снимок при закрытой базе пользователя».
func TestDiffSnapshotNamesClosedUserObjects(t *testing.T) {
	root, ws := wbSetup(t, true)
	xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
	dfCloseObjects(t, filepath.Join(root, ".git"))
	deWantMachine(t, ws, "sub/", "repository cannot store git objects", "objects")
}
