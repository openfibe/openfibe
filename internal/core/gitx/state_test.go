package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func staOf(t *testing.T, dir string) State {
	t.Helper()
	st, err := StateOf(context.Background(), dir)
	if err != nil {
		t.Fatalf("StateOf: %v", err)
	}
	return st
}

// project-without-git, design §1: вне репозитория, без коммитов, с коммитом, подкаталог.
func TestStateOf(t *testing.T) {
	iniConfig(t, iniUser)
	dir := t.TempDir()
	if st := staOf(t, dir); st != StateOutside {
		t.Fatalf("outside: %q", st)
	}
	iniGit(t, dir, "init", "-q")
	if st := staOf(t, dir); st != StateEmpty {
		t.Fatalf("no commits: %q", st)
	}
	iniGit(t, dir, "commit", "-q", "--allow-empty", "-m", "x")
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dir, sub} {
		if st := staOf(t, d); st != StateReady {
			t.Fatalf("%s: %q", d, st)
		}
	}
}

// desktop-app «Каталог, который git отверг»: отказ с причиной git, а не «вне репозитория».
func TestStateOfRejected(t *testing.T) {
	iniConfig(t, iniUser)
	bare := t.TempDir()
	iniGit(t, bare, "init", "-q", "--bare")
	broken := t.TempDir()
	iniGit(t, broken, "init", "-q")
	if err := os.Remove(filepath.Join(broken, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	below := filepath.Join(broken, "a")
	if err := os.Mkdir(below, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ dir, want string }{
		"bare": {bare, "bare repository"}, "broken": {broken, ".git"}, "below broken": {below, filepath.Join(broken, ".git")},
	} {
		st, err := StateOf(context.Background(), c.dir)
		var re *RejectedError
		if !errors.As(err, &re) || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: %q, %v", name, st, err)
		}
	}
	own := t.TempDir()
	iniGit(t, own, "init", "-q")
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	if _, err := StateOf(context.Background(), own); err == nil || !strings.Contains(err.Error(), "dubious ownership") {
		t.Errorf("another owner: %v", err)
	}
}

// desktop-app «Git не установлен»: состояние без ошибки, Run не запускает ничего.
func TestGitMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := Installed(); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Installed = %v", err)
	}
	if st := staOf(t, t.TempDir()); st != StateMissing {
		t.Fatalf("state = %q", st)
	}
	if _, err := Run(context.Background(), t.TempDir(), nil, nil, "version"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("Run = %v", err)
	}
}

// desktop-app «Заглушка git на macOS»: заглушка не запускается; git есть, если он лежит
// в каталоге инструментов или его находит xcode-select.
func TestStubGit(t *testing.T) {
	root := t.TempDir()
	tools := filepath.Join(root, "tools")
	if err := os.MkdirAll(filepath.Join(tools, "usr", "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	ask := func(ok bool) func() bool { return func() bool { return ok } }
	if stubReady([]string{filepath.Join(root, "none"), ""}, ask(false)) {
		t.Error("a stub without tools is git")
	}
	if !stubReady([]string{filepath.Join(root, "none")}, ask(true)) {
		t.Error("xcode-select is not asked")
	}
	if err := os.WriteFile(filepath.Join(tools, "usr", "bin", "git"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if !stubReady([]string{"", tools}, ask(false)) {
		t.Error("git in the tools directory is not found")
	}
}
