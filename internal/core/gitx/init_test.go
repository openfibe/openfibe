package gitx

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
			if err := iniCreate(t, dir); err != nil {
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
	if err := iniCreate(t, dir); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(iniGit(t, dir, "cat-file", "commit", "HEAD"), "gpgsig") {
		t.Fatal("the commit is signed")
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("a hook ran")
	}
}

// GIT_DIR и GIT_INDEX_FILE вызывающего не уводят репозиторий в другое место.
func TestInitIgnoresCallerRepository(t *testing.T) {
	iniConfig(t, iniUser)
	other := t.TempDir()
	dir := t.TempDir()
	t.Setenv("GIT_DIR", filepath.Join(other, "g"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, "index"))
	if err := iniCreate(t, dir); err != nil {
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
	if err := iniCreate(t, dir); err == nil || !strings.Contains(err.Error(), "ermission denied") {
		t.Fatalf("Init = %v", err)
	}
}

func iniSecret(p string) bool { return filepath.Base(p) == ".env" }

func iniPlan(t *testing.T, dir string) FirstCommit {
	t.Helper()
	fc, err := PlanFirstCommit(context.Background(), dir, iniSecret)
	if err != nil {
		t.Fatal(err)
	}
	return fc
}

// iniCreate — первый коммит из всего, что показал план.
func iniCreate(t *testing.T, dir string) error {
	t.Helper()
	fc, err := PlanFirstCommit(context.Background(), dir, iniSecret)
	if err != nil {
		return err
	}
	return CreateFirstCommit(context.Background(), dir, fc.Files, iniSecret)
}

func iniWrite(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// desktop-app «Согласие», «Секреты и зависимости», «Файл появился после показа»:
// план ничего не создаёт, в коммите — только показанное.
func TestFirstCommitOutside(t *testing.T) {
	iniConfig(t, iniUser+"[init]\n\tdefaultBranch = trunk\n")
	dir := t.TempDir()
	for _, p := range []string{"main.py", "a b/[x]*.txt", ".env", "web/node_modules/x/i.js", "web/node_modules/y.js", "log/x.log", ".fibe/runs/r", "gone.txt"} {
		iniWrite(t, dir, p, "x\n")
	}
	iniWrite(t, dir, ".gitignore", "*.log\n")
	iniWrite(t, dir, "big.bin", strings.Repeat("x", MaxFirstFile+1))
	if err := os.Mkdir(filepath.Join(dir, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	iniGit(t, filepath.Join(dir, "inner"), "init", "-q")
	iniWrite(t, dir, "inner/z", "x")
	fc := iniPlan(t, dir)
	if want := []string{".gitignore", "a b/[x]*.txt", "gone.txt", "main.py"}; !slices.Equal(fc.Files, want) || fc.State != StateOutside {
		t.Fatalf("files = %q, %s", fc.Files, fc.State)
	}
	if want := []Left{{".env", LeftSecret}, {"big.bin", LeftLarge}, {"inner/", LeftRepository}, {"web/node_modules/", LeftDependencies}}; !slices.Equal(fc.Left, want) {
		t.Fatalf("left = %+v", fc.Left)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		t.Fatal("the plan created a repository")
	}
	iniWrite(t, dir, "late.txt", "x")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	// Подложенный в ответ путь секрета не проходит.
	if err := CreateFirstCommit(context.Background(), dir, append(fc.Files, ".env", "../x"), iniSecret); err != nil {
		t.Fatal(err)
	}
	if got := iniGit(t, dir, "-c", "core.quotePath=false", "ls-tree", "-r", "--name-only", "HEAD"); got != ".gitignore\na b/[x]*.txt\nmain.py" {
		t.Fatalf("committed:\n%s", got)
	}
	if got := iniGit(t, dir, "log", "--format=%an <%ae>|%cn|%D"); got != "Ann <ann@example.com>|Ann|HEAD -> trunk" {
		t.Fatalf("log = %s", got)
	}
	if err := CreateFirstCommit(context.Background(), dir, fc.Files, iniSecret); !errors.Is(err, ErrHasCommits) {
		t.Fatalf("second commit: %v", err)
	}
}

// desktop-app «Репозиторий без коммитов»: ветка прежняя, проиндексированное пользователем
// показано и входит, даже если похоже на секрет.
func TestFirstCommitEmptyRepository(t *testing.T) {
	iniConfig(t, iniUser)
	dir := t.TempDir()
	iniGit(t, dir, "init", "-q", "-b", "work")
	iniWrite(t, dir, ".env", "x")
	iniWrite(t, dir, "a.txt", "x")
	iniGit(t, dir, "add", ".env")
	fc := iniPlan(t, dir)
	if fc.State != StateEmpty || !slices.Equal(fc.Files, []string{".env", "a.txt"}) || len(fc.Left) != 0 {
		t.Fatalf("plan = %+v", fc)
	}
	if err := iniCreate(t, dir); err != nil {
		t.Fatal(err)
	}
	if got := iniGit(t, dir, "ls-tree", "-r", "--name-only", "HEAD") + "|" + iniGit(t, dir, "symbolic-ref", "--short", "HEAD"); got != ".env\na.txt|work" {
		t.Fatalf("got %s", got)
	}
}

// desktop-app «Индекс изменился после показа»: непоказанное не коммитится молча.
func TestFirstCommitStagedAfterShow(t *testing.T) {
	iniConfig(t, iniUser)
	dir := t.TempDir()
	iniGit(t, dir, "init", "-q")
	iniWrite(t, dir, "a.txt", "x")
	fc := iniPlan(t, dir)
	iniWrite(t, dir, ".env", "x")
	iniGit(t, dir, "add", ".env")
	err := CreateFirstCommit(context.Background(), dir, fc.Files, iniSecret)
	if err == nil || !strings.Contains(err.Error(), ".env") {
		t.Fatalf("err = %v", err)
	}
	if st := staOf(t, dir); st != StateEmpty {
		t.Fatalf("state = %s", st)
	}
	if err := CreateFirstCommit(context.Background(), dir, iniPlan(t, dir).Files, iniSecret); err != nil {
		t.Fatal(err)
	}
}

// desktop-app «Коммитить нечего».
func TestFirstCommitNothing(t *testing.T) {
	iniConfig(t, iniUser)
	dir := t.TempDir()
	if fc := iniPlan(t, dir); len(fc.Files) != 0 || len(fc.Left) != 0 {
		t.Fatalf("plan = %+v", fc)
	}
	if err := iniCreate(t, dir); err != nil {
		t.Fatal(err)
	}
	if st := staOf(t, dir); st != StateReady {
		t.Fatalf("state = %s", st)
	}
}

// Повреждённый репозиторий: ни плана, ни вложенного репозитория.
func TestFirstCommitBroken(t *testing.T) {
	iniConfig(t, iniUser)
	dir := t.TempDir()
	iniGit(t, dir, "init", "-q")
	if err := os.Remove(filepath.Join(dir, ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	iniWrite(t, dir, "sub/a", "x")
	if err := CreateFirstCommit(context.Background(), filepath.Join(dir, "sub"), []string{"a"}, iniSecret); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Lstat(filepath.Join(dir, "sub", ".git")); err == nil {
		t.Fatal("a nested repository appeared")
	}
}
