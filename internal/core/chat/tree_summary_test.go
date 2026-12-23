package chat_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChatTreeSummary(t *testing.T) {
	t.Parallel()
	e, _ := isolatedChat(t)
	id := e.create() // старый диалог без привязки к копии
	git := swmGit(e)
	e.write("large.bin", "untracked data")
	// Если Git построит снимок, он запишет объект даже без копирования файла.
	blob := git("hash-object", "large.bin")
	assertNoBlob := func() {
		t.Helper()
		if strings.Contains(git("cat-file", "--batch-all-objects", "--batch-check=%(objectname)"), blob) {
			t.Fatal("opening a chat wrote an untracked blob")
		}
	}
	fresh := viewTree(e, e.create(), "summary", "")
	if fresh.State != "ready" {
		t.Fatal(fresh)
	}
	wtGone(t, filepath.Join(fresh.Root, "large.bin"))
	assertNoBlob()
	v := viewTree(e, id, "summary", "")
	if v.State != "choose" || v.Base != git("rev-parse", "HEAD") || v.Token == "" || len(v.Paths) != 0 || v.Source != e.root {
		t.Fatal(v)
	}
	assertNoBlob()
	if _, err := e.svc.Worktree(t.Context(), id, "create", v.Token, []string{"large.bin"}); err == nil {
		t.Fatal("summary authorized an import")
	}
	git("switch", "-q", "-c", "other")
	if _, err := e.svc.Worktree(t.Context(), id, "create", v.Token, nil); err == nil {
		t.Fatal("accepted a stale branch")
	}
	v = viewTree(e, id, "summary", "")
	git("commit", "--allow-empty", "-qm", "move")
	if _, err := e.svc.Worktree(t.Context(), id, "create", v.Token, nil); err == nil {
		t.Fatal("accepted a stale commit")
	}
	v = viewTree(e, id, "summary", "")
	created := viewTree(e, id, "create", v.Token)
	if created.State != "ready" || viewTree(e, id, "summary", "").Root != created.Root {
		t.Fatal(created)
	}
	if _, err := os.Stat(filepath.Join(created.Root, "large.bin")); !os.IsNotExist(err) {
		t.Fatal("imported an unselected file", err)
	}
	assertNoBlob()
}
