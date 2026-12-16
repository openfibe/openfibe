package snapshot_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// session-rollback «Проект вне git»: секретов и зависимостей в снимке нет, пока их не
// записал инструмент правки; .gitignore папки действует.
func TestTakeOutsideGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "none"))
	dir := t.TempDir()
	paths := []string{"a.py", ".env", "sub/.ENV.local", "sub/server.key", "node_modules/x/i.js", "log/x.log", ".gitignore"}
	for _, p := range paths {
		snpWrite(t, dir, p, "x\n", 0o644)
	}
	snpWrite(t, dir, ".gitignore", "*.log\n", 0o644)
	r := snpOpen(t, dir)
	got := snpEntries(t, r, snpTake(t, r, "").Tree, paths...)
	for p, want := range map[string]bool{"a.py": true, ".gitignore": true, ".env": false, "sub/.ENV.local": false,
		"sub/server.key": false, "node_modules/x/i.js": false, "log/x.log": false} {
		if ok := got[p].Blob != ""; ok != want {
			t.Errorf("%s in the snapshot: %v, want %v", p, ok, want)
		}
	}
	got = snpEntries(t, r, snpTake(t, r, "", ".env", "node_modules/x/i.js").Tree, paths...)
	for _, p := range []string{".env", "node_modules/x/i.js"} {
		if got[p].Blob == "" {
			t.Errorf("%s written by a tool is not in the snapshot", p)
		}
	}
}

// В репозитории границы прежние: решают правила git.
func TestTakeInsideGitKeepsRules(t *testing.T) {
	dir := snpProject(t)
	snpWrite(t, dir, ".env", "x\n", 0o644)
	snpWrite(t, dir, "node_modules/i.js", "x\n", 0o644)
	r := snpOpen(t, dir)
	if got := snpEntries(t, r, snpTake(t, r, "").Tree, ".env", "node_modules/i.js"); got[".env"].Blob == "" || got["node_modules/i.js"].Blob == "" {
		t.Fatalf("entries = %v", got)
	}
}

// session-rollback «Данные приложения внутри проекта»: открыта домашняя папка.
func TestTakeSkipsAppData(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("FIBE_SNAPSHOTS", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	root, err := snapshot.DefaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	snpWrite(t, home, "a.txt", "x", 0o644)
	snpWrite(t, home, ".gitignore", "!.local\n!sessions.db\n", 0o644)
	snpWrite(t, home, ".local/share/fibe/sessions.db", "x", 0o600)
	snpWrite(t, home, ".local/share/other/b.txt", "x", 0o644)
	for name, dir := range map[string]string{"default": root, "custom": filepath.Join(home, "snaps")} {
		t.Run(name, func(t *testing.T) {
			r, err := snapshot.Open(context.Background(), dir, home)
			if err != nil {
				t.Fatal(err)
			}
			first := snpTake(t, r, "")
			got := snpEntries(t, r, first.Tree, "a.txt", ".local/share/other/b.txt", ".local/share/fibe/sessions.db")
			if got["a.txt"].Mode == "" || got[".local/share/other/b.txt"].Mode == "" || got[".local/share/fibe/sessions.db"].Mode != "" {
				t.Fatalf("снимок: %+v", got)
			}
			if again := snpTake(t, r, ""); again.Tree != first.Tree {
				t.Fatal("снимок включает собственное хранилище")
			}
		})
	}
}
