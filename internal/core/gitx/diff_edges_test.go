package gitx

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Замороженные тесты change'а diff-git-edges (ревью e97505c): подмодуль в диффе,
// файл с именем коммита, attr.tree пользователя.

// deWorkspace создаёт копию вида isolated в dir и пишет в неё файлы часом раньше.
func deWorkspace(t *testing.T, dir, id string, isolated bool, edits map[string]string) (*Repo, *Workspace) {
	t.Helper()
	repo := NewRepo(dir)
	ws, err := repo.CreateWorkspace(context.Background(), WorkspaceOptions{TaskID: id, Name: "c1", BaseCommit: "HEAD", IsolatedSnapshot: isolated})
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	for p, body := range edits {
		full := filepath.Join(ws.Path, p)
		ocWrite(t, full, body, 0o644)
		if err := os.Chtimes(full, past, past); err != nil {
			t.Fatal(err)
		}
	}
	return repo, ws
}

func deBranch(t *testing.T, repo *Repo, id, patch string) {
	t.Helper()
	if _, _, err := repo.CreateResultBranch(context.Background(), ResultBranchOptions{TaskID: id, BaseCommit: "HEAD", FrozenBase: "HEAD", WinnerPatch: patch, CommitMsg: "m"}); err != nil {
		t.Fatalf("%s: ветка: %v\n%s", id, err, patch)
	}
}

// Сценарии «Кандидат склонировал репозиторий и…».
func TestDiffWithNestedRepoTakesIndexContent(t *testing.T) {
	ocUserConfig(t, "[user]\n\tname = t\n\temail = t@example.invalid\n[filter \"up\"]\n\tclean = tr a-z A-Z\n\tsmudge = cat\n")
	for _, moved := range []bool{false, true} {
		for id, isolated := range bfKinds {
			deNestedRepo(t, id, isolated, moved)
		}
	}
}

// deNestedRepo проверяет одну копию; moved — lib уже подмодуль в базовом коммите.
func deNestedRepo(t *testing.T, id string, isolated, moved bool) {
	t.Helper()
	dir := ocRepo(t, map[string]string{"run.bat": "a\nb\nc\nd\n"})
	// Две строки атрибутов, одна в run.bat, одна — ссылка на lib.
	lines := 4
	if moved {
		ocGit(t, dir, "init", "-q", "lib")
		ocGit(t, filepath.Join(dir, "lib"), "commit", "-q", "--allow-empty", "-m", "прежний")
		ocGit(t, dir, "add", "lib")
		ocGit(t, dir, "commit", "-q", "-m", "подмодуль")
		lines++ // прежняя ссылка удалена
	}
	attrs := "*.bat text eol=crlf\n*.dat filter=up\n"
	if isolated {
		// Файл под фильтром в снимке — отказ (exact_tree_fix3_test.go).
		attrs = "*.bat text eol=crlf\n*.dat binary\n"
	}
	repo, ws := deWorkspace(t, dir, id, isolated, map[string]string{
		".gitattributes": attrs,
		"run.bat":        "a\r\nb\r\nc\r\nd\r\ne\r\n",
		"x.dat":          "abc\x00def\n",
	})
	ocGit(t, ws.Path, "init", "-q", "lib")
	ocGit(t, filepath.Join(ws.Path, "lib"), "commit", "-q", "--allow-empty", "-m", "свой")
	diff, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if diff.DiffLines != lines || strings.Contains(diff.Patch, "\r\n") || !strings.Contains(diff.Patch, "\n+e\n") {
		t.Errorf("%s: DiffLines = %d:\n%q", id, diff.DiffLines, diff.Patch)
	}
	if !strings.Contains(diff.Patch, "+Subproject commit ") {
		t.Errorf("%s: в патче нет ссылки на lib:\n%s", id, diff.Patch)
	}
	deBranch(t, repo, id, diff.Patch)
	if want, got := ocGit(t, ws.Path, "rev-parse", ":x.dat"), ocGit(t, dir, "rev-parse", "fibe/"+id+":x.dat"); got != want {
		t.Errorf("%s: x.dat в ветке не совпадает с индексом", id)
	}
}

// Сценарий «Файл назван как базовый коммит».
func TestDiffFileNamedLikeBase(t *testing.T) {
	ocUserConfig(t, "")
	for id, isolated := range bfKinds {
		dir := ocRepo(t, map[string]string{"a.txt": "a\n"})
		_, ws := deWorkspace(t, dir, id, isolated, nil)
		name := ocGit(t, ws.Path, "rev-parse", "HEAD")
		ocWrite(t, filepath.Join(ws.Path, name), "содержимое\n", 0o644)
		diff, err := ws.Diff(context.Background())
		if err != nil || !strings.Contains(diff.Patch, "\n+содержимое\n") || !slices.Equal(diff.SourceFiles, []string{name}) {
			t.Errorf("%s: Diff: %v, %v\n%s", id, err, diff.SourceFiles, diff.Patch)
		}
		if isolated {
			continue
		}
		ch, err := ws.ChangesSince(context.Background(), name)
		if err != nil || !slices.Equal(ch.Added, []string{name}) {
			t.Errorf("ChangesSince: %v, %+v", err, ch)
		}
	}
}

// Сценарий «Настройка указывает на существующий коммит».
func TestUserAttrTreeIgnored(t *testing.T) {
	for id, isolated := range bfKinds {
		t.Run(id+"/файл", func(t *testing.T) {
			deAttrTree(t, id, isolated, func() { ocUserConfig(t, "[attr]\n\ttree = HEAD\n") })
		})
		t.Run(id+"/окружение", func(t *testing.T) {
			deAttrTree(t, id, isolated, func() {
				t.Setenv("GIT_CONFIG_COUNT", "1")
				t.Setenv("GIT_CONFIG_KEY_0", "attr.tree")
				t.Setenv("GIT_CONFIG_VALUE_0", "HEAD")
			})
		})
	}
}

func deAttrTree(t *testing.T, id string, isolated bool, set func()) {
	t.Helper()
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"a.txt": "a\n"})
	set()
	repo, ws := deWorkspace(t, dir, id, isolated, map[string]string{"a.txt": "a\nb\n"})
	diff, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	deBranch(t, repo, id, diff.Patch)
	if got := ocGit(t, dir, "show", "fibe/"+id+":a.txt"); got != "a\nb" {
		t.Errorf("%s: a.txt в ветке: %q", id, got)
	}
}
