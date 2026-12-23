package chat_test

import (
	"path/filepath"
	"testing"
)

func TestNewChatLocalBase(t *testing.T) {
	t.Parallel()
	e, _ := isolatedChat(t)
	git := swmGit(e)
	git("branch", "-M", "master")
	master := git("rev-parse", "HEAD")
	git("switch", "-qc", "main")
	git("commit", "--allow-empty", "-qm", "main")
	main := git("rev-parse", "HEAD")
	git("switch", "-qc", "dev")
	e.write("a.go", "package dev\n")
	git("commit", "-qam", "dev")
	dev := git("rev-parse", "HEAD")
	git("switch", "-qc", "feature", "master")
	git("commit", "--allow-empty", "-qm", "feature")
	git("update-ref", "refs/remotes/origin/dev", "HEAD")
	git("tag", "dev", "HEAD")
	e.write("a.go", "staged")
	git("add", "a.go")
	e.write("a.go", "disk")
	e.write("untracked", "local")
	index := git("ls-files", "-s")
	check := func(name, sha string) string {
		t.Helper()
		id := e.create()
		v := viewTree(e, id, "summary", "")
		if v.State != "ready" || v.SourceBranch != name || v.Base != sha || v.Root == e.root || v.Token != "" {
			t.Fatalf("want %s %s, got %+v", name, sha, v)
		}
		copyGit := wtGit(e, v.Root)
		if copyGit("rev-parse", "HEAD") != sha || copyGit("status", "--porcelain") != "" || wtTree(e, id).Baseline != git("rev-parse", sha+"^{tree}") {
			t.Fatal("wrong chat baseline")
		}
		wtGone(t, filepath.Join(v.Root, "untracked"))
		return id
	}
	id := check("dev", dev)
	if e.read("a.go") != "disk" || git("ls-files", "-s") != index || git("branch", "--show-current") != "feature" {
		t.Fatal("changed the source")
	}
	git("update-ref", "refs/heads/dev", "HEAD")
	check("dev", git("rev-parse", "HEAD"))
	git("branch", "-D", "dev")
	check("main", main)
	git("branch", "-D", "main")
	check("master", master)
	e.restart()
	if v := viewTree(e, id, "summary", ""); v.Base != dev || v.SourceBranch != "dev" || wtRead(t, filepath.Join(v.Root, "a.go")) != "package dev\n" {
		t.Fatal(v)
	}
}

func TestNewChatNoLocalBase(t *testing.T) {
	t.Parallel()
	e, _ := isolatedChat(t)
	git := swmGit(e)
	git("branch", "-M", "feature")
	git("tag", "main")
	git("update-ref", "refs/remotes/origin/dev", "HEAD")
	before := git("worktree", "list", "--porcelain")
	_, err := e.svc.Create(t.Context(), e.root)
	wtErr(t, err, "dev, main or master")
	all, err := e.store.Sessions(t.Context(), e.root, "")
	e.must(err)
	if len(all) != 0 || git("worktree", "list", "--porcelain") != before || git("branch", "--list", "fibe/*") != "" {
		t.Fatal("left a chat or branch behind")
	}
}

func TestNewChatIndependentOfHead(t *testing.T) {
	t.Parallel()
	e, _ := isolatedChat(t)
	git := swmGit(e)
	git("branch", "-M", "main")
	base := git("rev-parse", "HEAD")
	git("switch", "-q", "--detach")
	git("commit", "--allow-empty", "-qm", "detached")
	check := func() {
		t.Helper()
		v := viewTree(e, e.create(), "summary", "")
		if v.State != "ready" || v.Base != base || v.SourceBranch != "main" {
			t.Fatal(v)
		}
	}
	check()
	git("switch", "-q", "--orphan", "empty")
	check()
}

func TestNewChatMissingBaseSubdirectory(t *testing.T) {
	t.Parallel()
	e, _ := isolatedChat(t)
	git := swmGit(e)
	git("branch", "-M", "main")
	git("switch", "-qc", "feature")
	wtWrite(t, e.path("sub/a.txt"), "only in feature")
	git("add", "sub")
	git("commit", "-qm", "new project")
	before := git("worktree", "list", "--porcelain")
	_, err := e.svc.Create(t.Context(), e.path("sub"))
	wtErr(t, err, "project folder sub on main")
	all, err := e.store.Sessions(t.Context(), e.path("sub"), "")
	e.must(err)
	if len(all) != 0 || git("worktree", "list", "--porcelain") != before || git("branch", "--list", "fibe/*") != "" {
		t.Fatal("left a chat or branch for a missing project folder")
	}
}
