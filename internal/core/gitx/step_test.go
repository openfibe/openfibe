package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitStep(t *testing.T) {
	root := initTestRepo(t).Root
	ctx := context.Background()
	git := func(args ...string) string { return runGit(t, root, args...) }
	git("switch", "-c", "chat")
	write := func(p string) { writeTestFile(t, filepath.Join(root, p), "new\n") }
	write("conf/.env.local")
	write("[a")
	write("go.mod")
	git("add", "go.mod")
	if err := os.Remove(filepath.Join(root, "calc.go")); err != nil {
		t.Fatal(err)
	}
	write("ignored")
	writeTestFile(t, filepath.Join(root, ".gitignore"), "ignored\n")
	for _, p := range []string{"*", "conf/*", "conf", ":(glob)**", "ignored", "../x"} {
		if _, err := CommitStep(ctx, root, "chat", "step", []string{p}); err == nil {
			t.Fatal(p)
		}
	}
	write(".git/index.lock")
	if _, err := CommitStep(ctx, root, "chat", "step", []string{"[a"}); err == nil {
		t.Fatal("lock")
	}
	if err := os.Remove(filepath.Join(root, ".git/index.lock")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	git("config", "--unset", "user.name")
	git("config", "--unset", "user.email")
	if err := os.WriteFile(filepath.Join(root, ".git/hooks/pre-commit"), []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	sha, err := CommitStep(ctx, root, "chat", "step", []string{"[a", "calc.go"})
	if err != nil {
		t.Fatal(err)
	}
	if got := git("diff", "--name-only", sha+"^", sha); got != "[a\ncalc.go" || git("diff", "--cached", "--name-only") != "go.mod" || !strings.Contains(git("status", "--porcelain", "-uall"), ".env.local") {
		t.Fatal(got)
	}
	git("switch", "--detach")
	if _, err := CommitStep(ctx, root, "chat", "step", []string{"go.mod"}); !errors.Is(err, ErrWrongBranch) {
		t.Fatal(err)
	}
}
