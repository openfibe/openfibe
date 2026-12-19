package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func irGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestInspectorRealRegistrationOfRemovedWorktree(t *testing.T) {
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	irGit(t, repo, "init", "-q", "-b", "main")
	irGit(t, repo, "commit", "-q", "--allow-empty", "-m", "init")
	wtParent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(wtParent, "linked")
	irGit(t, repo, "worktree", "add", "-q", "-b", "feat", wt)
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}

	insp := NewInspector(nil)
	id, at, ok, err := insp.Registration(context.Background(), repo, wt)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	entries, _ := os.ReadDir(filepath.Join(repo, ".git", "worktrees"))
	if len(entries) != 1 || id != entries[0].Name() {
		t.Fatalf("id = %q, entries = %v", id, entries)
	}
	st, err := os.Stat(filepath.Join(repo, ".git", "worktrees", id, "commondir"))
	if err != nil {
		t.Fatal(err)
	}
	if !at.Equal(st.ModTime()) {
		t.Fatalf("at = %v, mtime = %v", at, st.ModTime())
	}
	if _, _, ok, err := insp.Registration(context.Background(), repo, filepath.Join(wtParent, "nope")); ok || err != nil {
		t.Fatalf("unknown: ok=%v err=%v", ok, err)
	}

	base, ok, err := insp.DetectBase(context.Background(), repo)
	if err != nil || !ok || base.Short != "main" || base.Name != "main" {
		t.Fatalf("base=%+v ok=%v err=%v", base, ok, err)
	}
}
