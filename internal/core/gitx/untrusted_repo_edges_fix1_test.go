package gitx

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Замороженные тесты ревью 004e033 change'а untrusted-repo-edges: каталог .fibe,
// который завёл сам fibe, не мешает следующей рабочей копии.

func urTwice(t *testing.T, dir string) {
	t.Helper()
	r := NewRepo(dir)
	for _, name := range []string{"c1", "c2"} {
		if _, err := r.CreateWorkspace(context.Background(), WorkspaceOptions{TaskID: "t", Name: name, BaseCommit: "HEAD"}); err != nil {
			t.Fatalf("копия %s: %v", name, err)
		}
	}
}

// Сценарий «Каталог без рабочего дерева».
func TestFibeDirWithoutWorkTree(t *testing.T) {
	ocUserConfig(t, "")
	src := ocRepo(t, map[string]string{"x.go": "package x\n"})
	proj := t.TempDir()
	ocGit(t, proj, "clone", "-q", "--bare", src, ".bare")
	ocWrite(t, filepath.Join(proj, ".git"), "gitdir: ./.bare\n", 0o644)
	urTwice(t, proj)
}

// Сценарий «Ненаполненный подмодуль».
func TestFibeUnpopulatedSubmodule(t *testing.T) {
	ocUserConfig(t, "")
	sub := ocRepo(t, map[string]string{"y.go": "package y\n"})
	src := ocRepo(t, map[string]string{"x.go": "package x\n"})
	ocGit(t, src, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "-f", sub, ".fibe")
	ocGit(t, src, "commit", "-qm", "sub")
	clone := filepath.Join(t.TempDir(), "clone")
	ocGit(t, src, "clone", "-q", src, clone)
	urTwice(t, clone)
}

// Сценарий «Ссылки на диске уже нет»: ссылку заменил обычный каталог.
func TestFibeLinkReplacedByDirectory(t *testing.T) {
	victim := urVictim(t)
	before := urFiles(t, victim)
	dir := urLink(t, ".fibe/wt", victim)
	wt := filepath.Join(dir, ".fibe", "wt")
	if err := os.Remove(wt); err != nil {
		t.Fatal(err)
	}
	urMkdir(t, wt)
	urTwice(t, dir)
	if after := urFiles(t, victim); after != before {
		t.Errorf("чужой каталог изменён:\n%s", after)
	}
}
