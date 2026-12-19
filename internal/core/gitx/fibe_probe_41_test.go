package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: Location из подкаталога связанного worktree и через симлинк на главный.
func TestProbe41LocationSubdirAndMainSymlink(t *testing.T) {
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	main := filepath.Join(tmp, "main")
	wt := filepath.Join(tmp, "wt x")
	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run(main, "init", "-q", "-b", "main")
	run(main, "commit", "-q", "--allow-empty", "-m", "x")
	run(main, "worktree", "add", "-q", "-b", "w", wt)
	if err := os.MkdirAll(filepath.Join(wt, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(tmp, "link")
	if err := os.Symlink(main, link); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	loc, err := gitx.NewRepo(filepath.Join(wt, "sub", "deep")).Location(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !loc.Linked || loc.MainPath != main || loc.GitDir == loc.CommonDir {
		t.Errorf("subdir: %+v", loc)
	}
	if loc.CommonDir != filepath.Join(main, ".git") {
		t.Errorf("common dir: %q", loc.CommonDir)
	}

	loc, err = gitx.NewRepo(link).Location(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if loc.Linked || loc.MainPath != main || loc.GitDir != loc.CommonDir {
		t.Errorf("main via symlink: %+v", loc)
	}

	if _, err := gitx.NewRepo(t.TempDir()).Location(ctx); err == nil {
		t.Error("want error outside a repo")
	}
}
