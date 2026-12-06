package gitx

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// add-test-author: CommitFiles коммитит набор файлов поверх Parent во временной
// рабочей копии, не трогая ветку, HEAD и рабочее дерево пользователя.

func TestCommitFilesCreatesCommitOnParent(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	parent := runGit(t, repo.Root, "rev-parse", "HEAD")

	// Незакоммиченное состояние пользователя — не должно измениться.
	writeTestFile(t, filepath.Join(repo.Root, "user_note.txt"), "черновик пользователя\n")
	statusBefore := runGit(t, repo.Root, "status", "--porcelain")
	branchBefore := runGit(t, repo.Root, "rev-parse", "--abbrev-ref", "HEAD")

	files := map[string][]byte{
		"calc_ta_test.go":        []byte("package demo\n\nimport \"testing\"\n\nfunc TestAddTA(t *testing.T) { if Add(2, 3) != 5 { t.Fatal(\"fail\") } }\n"),
		"sub/testdata/input.txt": []byte("1 2\n"),
	}
	sha, patch, err := repo.CommitFiles(ctx, CommitFilesOptions{
		TaskID:  "cf1",
		Name:    "test-author1-commit",
		Parent:  parent,
		Files:   files,
		Message: "fibe: test_author tests cf1",
	})
	if err != nil {
		t.Fatalf("CommitFiles: %v", err)
	}
	if sha == "" || sha == parent {
		t.Fatalf("ожидали новый коммит, получили %q", sha)
	}
	if got := runGit(t, repo.Root, "rev-parse", sha+"^"); got != parent {
		t.Fatalf("родитель коммита %s, ожидали %s", got, parent)
	}
	names := strings.Fields(runGit(t, repo.Root, "diff", "--name-only", parent, sha))
	sort.Strings(names)
	want := []string{"calc_ta_test.go", "sub/testdata/input.txt"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("изменённые пути %v, ожидали %v", names, want)
	}
	if got := runGit(t, repo.Root, "show", sha+":calc_ta_test.go"); !strings.Contains(got, "TestAddTA") {
		t.Fatalf("содержимое файла в коммите не совпадает: %q", got)
	}
	for _, p := range want {
		if !strings.Contains(patch, p) {
			t.Fatalf("patch должен называть %s:\n%s", p, patch)
		}
	}
	if !strings.Contains(patch, "TestAddTA") {
		t.Fatalf("patch должен содержать текст файла:\n%s", patch)
	}

	// Пользователь: HEAD, ветка, рабочее дерево — без изменений.
	if got := runGit(t, repo.Root, "rev-parse", "HEAD"); got != parent {
		t.Fatalf("HEAD пользователя изменился: %s", got)
	}
	if got := runGit(t, repo.Root, "rev-parse", "--abbrev-ref", "HEAD"); got != branchBefore {
		t.Fatalf("текущая ветка изменилась: %s", got)
	}
	if got := runGit(t, repo.Root, "status", "--porcelain"); got != statusBefore {
		t.Fatalf("рабочее дерево пользователя изменилось:\nдо: %q\nпосле: %q", statusBefore, got)
	}
	if _, err := os.Stat(filepath.Join(repo.Root, "calc_ta_test.go")); err == nil {
		t.Fatalf("файл не должен появляться в рабочем дереве пользователя")
	}
	// Временная рабочая копия удалена и не зарегистрирована.
	if _, err := os.Stat(filepath.Join(repo.Root, ".fibe", "wt", "cf1-test-author1-commit")); err == nil {
		t.Fatalf("временная рабочая копия должна быть удалена")
	}
	if wl := runGit(t, repo.Root, "worktree", "list"); strings.Contains(wl, "cf1-test-author1-commit") {
		t.Fatalf("временная рабочая копия осталась зарегистрированной:\n%s", wl)
	}
}

func TestCommitFilesRejectsBadPaths(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	parent := runGit(t, repo.Root, "rev-parse", "HEAD")
	abs := filepath.Join(t.TempDir(), "evil_test.go")

	cases := map[string]map[string][]byte{
		"выход за корень": {"../evil_test.go": []byte("package demo\n")},
		"вложенный выход": {"sub/../../evil_test.go": []byte("package demo\n")},
		"абсолютный путь": {abs: []byte("package demo\n")},
		"пустой набор":    {},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := repo.CommitFiles(ctx, CommitFilesOptions{
				TaskID:  "cf-bad",
				Name:    "commit",
				Parent:  parent,
				Files:   files,
				Message: "x",
			})
			if err == nil {
				t.Fatalf("ожидали ошибку для %v", files)
			}
		})
	}
	if _, err := os.Stat(abs); err == nil {
		t.Fatalf("файл по абсолютному пути не должен создаваться")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(repo.Root), "evil_test.go")); err == nil {
		t.Fatalf("файл вне репозитория не должен создаваться")
	}
	if got := runGit(t, repo.Root, "rev-parse", "HEAD"); got != parent {
		t.Fatalf("HEAD пользователя изменился: %s", got)
	}
}

// Остаток прошлого прогона с тем же --id на месте временной рабочей копии не мешает.
func TestCommitFilesReusesStaleDir(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	parent := runGit(t, repo.Root, "rev-parse", "HEAD")
	writeTestFile(t, filepath.Join(repo.Root, ".fibe", "wt", "cf-stale-commit", "junk.txt"), "мусор\n")

	sha, _, err := repo.CommitFiles(ctx, CommitFilesOptions{
		TaskID:  "cf-stale",
		Name:    "commit",
		Parent:  parent,
		Files:   map[string][]byte{"a_test.go": []byte("package demo\n")},
		Message: "x",
	})
	if err != nil {
		t.Fatalf("CommitFiles поверх остатка прошлого прогона: %v", err)
	}
	if names := runGit(t, repo.Root, "diff", "--name-only", parent, sha); names != "a_test.go" {
		t.Fatalf("в коммите должен быть только a_test.go, получили %q", names)
	}
}
