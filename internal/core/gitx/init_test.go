package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// iniGit — вывод git в каталоге dir.
func iniGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// iniConfig — настройки git пользователя на время теста.
func iniConfig(t *testing.T, text string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", f)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

const iniUser = "[user]\n\tname = Ann\n\temail = ann@example.com\n"

func iniCan(t *testing.T, dir string) bool {
	t.Helper()
	ok, err := CanInit(context.Background(), dir)
	if err != nil {
		t.Fatalf("CanInit: %v", err)
	}
	return ok
}

// desktop-app «Согласие»: один пустой коммит от имени пользователя, ветка — из его настроек.
func TestInitEmptyDir(t *testing.T) {
	iniConfig(t, iniUser+"[init]\n\tdefaultBranch = trunk\n")
	dir := t.TempDir()
	if !iniCan(t, dir) {
		t.Fatal("CanInit = false for a directory outside git")
	}
	if err := Init(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if got := iniGit(t, dir, "rev-list", "--count", "HEAD"); got != "1" {
		t.Fatalf("commits = %s", got)
	}
	if got := iniGit(t, dir, "log", "-1", "--format=%an <%ae>|%cn"); got != "Ann <ann@example.com>|Ann" {
		t.Fatalf("author = %s", got)
	}
	if got := iniGit(t, dir, "symbolic-ref", "--short", "HEAD"); got != "trunk" {
		t.Fatalf("branch = %s", got)
	}
	if iniCan(t, dir) {
		t.Fatal("CanInit = true for a repository")
	}
}

// desktop-app «В каталоге есть файлы».
func TestInitKeepsFilesUntracked(t *testing.T) {
	iniConfig(t, iniUser)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("KEY=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Init(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if got := iniGit(t, dir, "ls-tree", "-r", "HEAD"); got != "" {
		t.Fatalf("committed: %s", got)
	}
	if got := iniGit(t, dir, "status", "--porcelain"); got != "?? .env" {
		t.Fatalf("status = %q", got)
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".env")); err != nil || string(b) != "KEY=1\n" {
		t.Fatalf(".env = %q, %v", b, err)
	}
}

// desktop-app «Имя и почта git не заданы»: и когда нет только одного из них.
func TestInitWithoutIdentity(t *testing.T) {
	for name, cfg := range map[string]string{
		"empty":   "[user]\n\tname =\n\temail = ann@example.com\n",
		"nothing": "[user]\n\tuseConfigOnly = true\n",
		"no mail": "[user]\n\tname = Ann\n\tuseConfigOnly = true\n",
	} {
		t.Run(name, func(t *testing.T) {
			iniConfig(t, cfg)
			dir := t.TempDir()
			if err := Init(context.Background(), dir); err != nil {
				t.Fatal(err)
			}
			if got := iniGit(t, dir, "log", "-1", "--format=%an <%ae>"); got != "openfibe <openfibe@local>" {
				t.Fatalf("author = %s", got)
			}
		})
	}
}

// desktop-app «Подпись и хуки пользователя».
func TestInitNoSigningNoHooks(t *testing.T) {
	hooks := t.TempDir()
	mark := filepath.Join(t.TempDir(), "ran")
	for _, name := range []string{"pre-commit", "commit-msg", "post-commit"} {
		if err := os.WriteFile(filepath.Join(hooks, name), []byte("#!/bin/sh\ntouch '"+mark+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	iniConfig(t, iniUser+"[commit]\n\tgpgSign = true\n[gpg]\n\tprogram = /usr/bin/false\n[core]\n\thooksPath = "+hooks+"\n")
	dir := t.TempDir()
	if err := Init(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(iniGit(t, dir, "cat-file", "commit", "HEAD"), "gpgsig") {
		t.Fatal("the commit is signed")
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("a hook ran")
	}
}

// desktop-app «Каталог, который git отверг» и «Репозиторий появился, пока вопрос открыт».
func TestInitRefused(t *testing.T) {
	iniConfig(t, iniUser)
	cases := map[string]func(t *testing.T, dir string) string{
		"subdirectory of a repository": func(t *testing.T, dir string) string {
			iniGit(t, dir, "init", "-q")
			sub := filepath.Join(dir, "sub")
			if err := os.Mkdir(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			return sub
		},
		"bare repository": func(t *testing.T, dir string) string {
			iniGit(t, dir, "init", "-q", "--bare")
			return dir
		},
		"broken .git file": func(t *testing.T, dir string) string {
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /nowhere/x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return dir
		},
		"broken .git directory": func(t *testing.T, dir string) string {
			if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
				t.Fatal(err)
			}
			return dir
		},
		"below a broken .git file": func(t *testing.T, dir string) string {
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /nowhere/x\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			sub := filepath.Join(dir, "sub")
			if err := os.Mkdir(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			return sub
		},
		"below a broken .git directory": func(t *testing.T, dir string) string {
			iniGit(t, dir, "init", "-q")
			if err := os.Remove(filepath.Join(dir, ".git", "HEAD")); err != nil {
				t.Fatal(err)
			}
			sub := filepath.Join(dir, "a", "b")
			if err := os.MkdirAll(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			return sub
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			top := t.TempDir()
			dir := prepare(t, top)
			before := iniTree(t, top)
			if iniCan(t, dir) {
				t.Error("CanInit = true")
			}
			if err := Init(context.Background(), dir); err == nil || !strings.Contains(err.Error(), dir) {
				t.Errorf("Init = %v", err)
			}
			if after := iniTree(t, top); after != before {
				t.Errorf("files changed:\n%s\nwas:\n%s", after, before)
			}
		})
	}
}

func iniTree(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		b.WriteString(p + "\n")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Чужой владелец: git отвечает тем же кодом 128, что и вне репозитория. Репозиторий
// «голый»: записи .git нет, и ответ даёт только git.
func TestCanInitDubiousOwnership(t *testing.T) {
	iniConfig(t, iniUser)
	dir := t.TempDir()
	iniGit(t, dir, "init", "-q", "--bare")
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	if iniCan(t, dir) {
		t.Fatal("CanInit = true for a repository of another owner")
	}
}

// GIT_DIR и GIT_INDEX_FILE вызывающего не уводят репозиторий в другое место.
func TestInitIgnoresCallerRepository(t *testing.T) {
	iniConfig(t, iniUser)
	other := t.TempDir()
	dir := t.TempDir()
	t.Setenv("GIT_DIR", filepath.Join(other, "g"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, "index"))
	if err := Init(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(other); len(entries) != 0 {
		t.Fatalf("written outside: %v", entries)
	}
}

// desktop-app «Создать не удалось»: в ошибке ответ git.
func TestInitReadOnlyDir(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores the mode")
	}
	iniConfig(t, iniUser)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := Init(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "ermission denied") {
		t.Fatalf("Init = %v", err)
	}
}

// Нет каталога — ошибка, а не «можно создать».
func TestCanInitMissingDir(t *testing.T) {
	if ok, err := CanInit(context.Background(), filepath.Join(t.TempDir(), "x")); ok || err == nil {
		t.Fatalf("CanInit = %v, %v", ok, err)
	}
}
