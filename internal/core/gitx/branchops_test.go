package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// boRepo — тестовый репозиторий на ветке main (один коммит, файл f) с изоляцией
// пользовательской конфигурации git (GIT_CONFIG_GLOBAL/SYSTEM = /dev/null).
func boRepo(t *testing.T) (string, *Repo) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	return hsRepo(t)
}

// boHead — короткое имя текущей ветки: git symbolic-ref --short HEAD.
func boHead(t *testing.T, dir string) string {
	t.Helper()
	return runGit(t, dir, "symbolic-ref", "--short", "HEAD")
}

// boInvalidNames — имена веток, которые CheckBranchName отклоняет.
var boInvalidNames = []string{"", "-x", "--help", "@{-1}", "@", "HEAD", "a..b", "a b", "x.lock"}

// boFileContent — содержимое файла на диске.
func boFileContent(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// boGitError — ошибка обязательна и является *GitError с непустым stderr.
func boGitError(t *testing.T, err error, what string) *GitError {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: ожидали ошибку, получили nil", what)
	}
	var ge *GitError
	if !errors.As(err, &ge) {
		t.Fatalf("%s: err=%T %v, ожидали *GitError", what, err, err)
	}
	if strings.TrimSpace(ge.Stderr) == "" {
		t.Fatalf("%s: stderr пуст, err=%v", what, err)
	}
	return ge
}

// boHasBranch — есть ли в списке локальных ветках имя name.
func boHasBranch(branches []LocalBranch, name string) bool {
	for _, b := range branches {
		if b.Name == name {
			return true
		}
	}
	return false
}

// CreateBranch создаёт ветку от HEAD и переключается на неё; повторный вызов
// для той же ветки — ErrBranchExists.
func TestBranchOpsCreateBranch(t *testing.T) {
	dir, repo := boRepo(t)
	ctx := context.Background()

	if err := repo.CreateBranch(ctx, "feature/x"); err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if got := boHead(t, dir); got != "feature/x" {
		t.Fatalf("после CreateBranch HEAD=%q, ожидали %q", got, "feature/x")
	}

	err := repo.CreateBranch(ctx, "feature/x")
	if !errors.Is(err, ErrBranchExists) {
		t.Fatalf("повторный CreateBranch: err=%v, ожидали ErrBranchExists", err)
	}
	if got := boHead(t, dir); got != "feature/x" {
		t.Fatalf("HEAD после отказа=%q, ожидали %q", got, "feature/x")
	}
}

// CheckBranchName отклоняет некорректные имена (пустое, дефис, @-имена, HEAD,
// a..b, пробел, .lock) и принимает корректные.
func TestBranchOpsCheckBranchName(t *testing.T) {
	_, repo := boRepo(t)
	ctx := context.Background()

	for _, bad := range boInvalidNames {
		if err := repo.CheckBranchName(ctx, bad); !errors.Is(err, ErrInvalidBranchName) {
			t.Errorf("CheckBranchName(%q): err=%v, ожидали ErrInvalidBranchName", bad, err)
		}
	}
	for _, good := range []string{"feature/x", "fix-1"} {
		if err := repo.CheckBranchName(ctx, good); err != nil {
			t.Errorf("CheckBranchName(%q): %v, ожидали nil", good, err)
		}
	}
}

// SwitchBranch и CreateBranch с некорректным именем — ErrInvalidBranchName,
// HEAD остаётся на main.
func TestBranchOpsInvalidNameKeepsHead(t *testing.T) {
	dir, repo := boRepo(t)
	ctx := context.Background()

	for _, bad := range boInvalidNames {
		if err := repo.SwitchBranch(ctx, bad); !errors.Is(err, ErrInvalidBranchName) {
			t.Errorf("SwitchBranch(%q): err=%v, ожидали ErrInvalidBranchName", bad, err)
		}
		if err := repo.CreateBranch(ctx, bad); !errors.Is(err, ErrInvalidBranchName) {
			t.Errorf("CreateBranch(%q): err=%v, ожидали ErrInvalidBranchName", bad, err)
		}
		if got := boHead(t, dir); got != "main" {
			t.Fatalf("после имени %q HEAD=%q, ожидали %q", bad, got, "main")
		}
	}
}

// SwitchBranch с main из feature/x: возвращает nil, HEAD — main.
func TestBranchOpsSwitchBack(t *testing.T) {
	dir, repo := boRepo(t)
	ctx := context.Background()

	if err := repo.CreateBranch(ctx, "feature/x"); err != nil {
		t.Fatalf("CreateBranch: %v", err)
	}
	if err := repo.SwitchBranch(ctx, "main"); err != nil {
		t.Fatalf("SwitchBranch(main): %v", err)
	}
	if got := boHead(t, dir); got != "main" {
		t.Fatalf("HEAD=%q, ожидали %q", got, "main")
	}
}

// SwitchBranch с именем отсутствующей локальной ветки — ErrBranchMissing.
func TestBranchOpsSwitchMissing(t *testing.T) {
	dir, repo := boRepo(t)
	ctx := context.Background()

	if err := repo.SwitchBranch(ctx, "nope"); !errors.Is(err, ErrBranchMissing) {
		t.Fatalf("SwitchBranch(nope): err=%v, ожидали ErrBranchMissing", err)
	}
	if got := boHead(t, dir); got != "main" {
		t.Fatalf("HEAD=%q, ожидали %q", got, "main")
	}
}

// --no-guess: ветка существует только на remote origin (remote-only),
// SwitchBranch — ErrBranchMissing, локальная ветка не создаётся, HEAD не меняется.
func TestBranchOpsSwitchNoGuessRemoteOnly(t *testing.T) {
	dir, repo := boRepo(t)
	ctx := context.Background()

	remote := t.TempDir()
	runGit(t, remote, "init", "-q", "-b", "main")
	runGit(t, remote, "config", "user.name", "test")
	runGit(t, remote, "config", "user.email", "test@local")
	writeTestFile(t, filepath.Join(remote, "r.txt"), "r\n")
	runGit(t, remote, "add", "-A")
	runGit(t, remote, "commit", "-qm", "initial")
	runGit(t, remote, "checkout", "-q", "-b", "remote-only")
	writeTestFile(t, filepath.Join(remote, "ro.txt"), "ro\n")
	runGit(t, remote, "add", "-A")
	runGit(t, remote, "commit", "-qm", "remote only")

	runGit(t, dir, "remote", "add", "origin", remote)
	runGit(t, dir, "fetch", "-q", "origin")

	if err := repo.SwitchBranch(ctx, "remote-only"); !errors.Is(err, ErrBranchMissing) {
		t.Fatalf("SwitchBranch(remote-only): err=%v, ожидали ErrBranchMissing", err)
	}
	branches, err := repo.LocalBranches(ctx)
	if err != nil {
		t.Fatalf("LocalBranches: %v", err)
	}
	if boHasBranch(branches, "remote-only") {
		t.Fatalf("локальная ветка remote-only не должна была создаться: %+v", branches)
	}
	if got := boHead(t, dir); got != "main" {
		t.Fatalf("HEAD=%q, ожидали %q", got, "main")
	}
}

// Ветка занята другим worktree: SwitchBranch — *GitError с непустым stderr,
// HEAD остаётся на main.
func TestBranchOpsSwitchInOtherWorktree(t *testing.T) {
	dir, repo := boRepo(t)
	ctx := context.Background()

	wt := filepath.Join(t.TempDir(), "wt")
	runGit(t, dir, "worktree", "add", "-q", "-b", "other", wt)

	boGitError(t, repo.SwitchBranch(ctx, "other"), "SwitchBranch(other) из другого worktree")
	if got := boHead(t, dir); got != "main" {
		t.Fatalf("HEAD=%q, ожидали %q", got, "main")
	}
}

// Конфликт с неотслеживаемым файлом: ветка b отслеживает u.txt, на main лежит
// другой u.txt вне индекса — SwitchBranch(b) отказывает (*GitError), HEAD и
// содержимое файла не меняются.
func TestBranchOpsSwitchUntrackedConflict(t *testing.T) {
	dir, repo := boRepo(t)
	ctx := context.Background()

	runGit(t, dir, "checkout", "-q", "-b", "b")
	writeTestFile(t, filepath.Join(dir, "u.txt"), "b content\n")
	runGit(t, dir, "add", "u.txt")
	runGit(t, dir, "commit", "-qm", "u.txt")
	runGit(t, dir, "checkout", "-q", "main") // u.txt отслеживался в b — git его убирает

	const local = "local untracked\n"
	writeTestFile(t, filepath.Join(dir, "u.txt"), local)

	boGitError(t, repo.SwitchBranch(ctx, "b"), "SwitchBranch(b) с конфликтом u.txt")
	if got := boHead(t, dir); got != "main" {
		t.Fatalf("HEAD=%q, ожидали %q", got, "main")
	}
	if got := boFileContent(t, filepath.Join(dir, "u.txt")); got != local {
		t.Fatalf("u.txt=%q, ожидали %q", got, local)
	}
}

// Конфликт с игнорируемым файлом (--no-overwrite-ignore): .gitignore на main
// содержит cfg.yaml, локально есть игнорируемый cfg.yaml, ветка c отслеживает
// cfg.yaml с другим содержимым — SwitchBranch(c) отказывает (*GitError), HEAD
// и локальный файл не меняются.
func TestBranchOpsSwitchIgnoredConflict(t *testing.T) {
	dir, repo := boRepo(t)
	ctx := context.Background()

	writeTestFile(t, filepath.Join(dir, ".gitignore"), "cfg.yaml\n")
	runGit(t, dir, "add", ".gitignore")
	runGit(t, dir, "commit", "-qm", "ignore cfg")

	runGit(t, dir, "checkout", "-q", "-b", "c")
	writeTestFile(t, filepath.Join(dir, "cfg.yaml"), "c content\n")
	runGit(t, dir, "add", "-f", "cfg.yaml")
	runGit(t, dir, "commit", "-qm", "cfg")
	runGit(t, dir, "checkout", "-q", "main") // cfg.yaml отслеживался в c — git его убирает

	const local = "local content\n"
	writeTestFile(t, filepath.Join(dir, "cfg.yaml"), local)

	boGitError(t, repo.SwitchBranch(ctx, "c"), "SwitchBranch(c) с игнорируемым cfg.yaml")
	if got := boHead(t, dir); got != "main" {
		t.Fatalf("HEAD=%q, ожидали %q", got, "main")
	}
	if got := boFileContent(t, filepath.Join(dir, "cfg.yaml")); got != local {
		t.Fatalf("cfg.yaml=%q, ожидали %q", got, local)
	}
}

// Методы списка вне git-репозитория: LocalBranches, Worktrees и Location
// возвращают *GitError с непустым stderr.
func TestBranchOpsListErrorsOnPlainDir(t *testing.T) {
	dir := t.TempDir() // обычный каталог, не репозиторий
	repo := NewRepo(dir)
	ctx := context.Background()

	if _, err := repo.LocalBranches(ctx); err == nil {
		t.Fatal("LocalBranches: ожидали ошибку")
	} else {
		boGitError(t, err, "LocalBranches")
	}
	if _, err := repo.Worktrees(ctx); err == nil {
		t.Fatal("Worktrees: ожидали ошибку")
	} else {
		boGitError(t, err, "Worktrees")
	}
	if _, err := repo.Location(ctx); err == nil {
		t.Fatal("Location: ожидали ошибку")
	} else {
		boGitError(t, err, "Location")
	}
}
