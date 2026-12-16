package snapshot_test

import (
	"path/filepath"
	"testing"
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
