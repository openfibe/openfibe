package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а exact-candidate-tree, круг fix1 (ревью c59043e).

// Сценарий «CRLF под закоммиченным text».
func TestSnapshotKeepsCommittedCRLF(t *testing.T) {
	for _, attr := range []string{"*.txt text", "* text=auto", "* text eol=lf"} {
		t.Run(attr, func(t *testing.T) {
			ocUserConfig(t, "")
			dir := ocRepo(t, map[string]string{"c.txt": "1\r\n2\r\n"})
			ocWrite(t, filepath.Join(dir, ".gitattributes"), attr+"\n", 0o644)
			ocGit(t, dir, "add", ".gitattributes")
			ocGit(t, dir, "commit", "-qm", "attr")
			repo, ws := etWorkspace(t, dir, "ef", true, "HEAD")
			if got, want := etTree(t, ws.Path, "HEAD"), etTree(t, dir, "HEAD"); got != want {
				t.Fatalf("дерево снимка %s, базы %s", got, want)
			}
			ocWrite(t, filepath.Join(ws.Path, "c.txt"), "1\r\n2\r\n3\r\n", 0o644)
			diff := etDiff(t, ws)
			want := ocGit(t, ws.Path, "write-tree")
			branch, _, err := repo.CreateResultBranch(context.Background(), ResultBranchOptions{
				TaskID: "ef", BaseCommit: "HEAD", FrozenBase: "HEAD", WinnerPatch: diff.Patch, CommitMsg: "m",
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := etTree(t, dir, branch); got != want {
				t.Fatalf("дерево ветки %s, победителя %s", got, want)
			}
		})
	}
}

// Сценарий «Разделённый индекс пользователя».
func TestSnapshotLeavesUserSplitIndex(t *testing.T) {
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"c.txt": "1\r\n2\r\n"})
	ocWrite(t, filepath.Join(dir, ".gitattributes"), "*.txt text\n", 0o644)
	ocGit(t, dir, "add", ".gitattributes")
	ocGit(t, dir, "commit", "-qm", "attr")
	ocGit(t, dir, "config", "core.splitIndex", "true")
	shared := func() string {
		t.Helper()
		names, err := filepath.Glob(filepath.Join(dir, ".git", "sharedindex.*"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(names, " ")
	}
	index := filepath.Join(dir, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	names := shared()
	etWorkspace(t, dir, "ef", true, "HEAD")
	if got := shared(); got != names {
		t.Errorf("общие индексы в .git пользователя: было %q, стало %q", names, got)
	}
	if after, err := os.ReadFile(index); err != nil || string(after) != string(before) {
		t.Errorf("индекс пользователя изменён: %v", err)
	}
}

// etFoldsCase — файловая система каталога dir не различает регистр имён.
func etFoldsCase(t *testing.T, dir string) bool {
	t.Helper()
	ocWrite(t, filepath.Join(dir, "case-probe"), "", 0o644)
	_, err := os.Stat(filepath.Join(dir, "CASE-PROBE"))
	return err == nil
}

// Сценарий «Имена различаются только регистром».
func TestSnapshotWithCaseTwins(t *testing.T) {
	if !etFoldsCase(t, t.TempDir()) {
		t.Skip("файловая система различает регистр")
	}
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"a.txt": "строчная\n"})
	ocWrite(t, filepath.Join(dir, "upper"), "прописная\n", 0o644)
	ocGit(t, dir, "update-index", "--add", "--cacheinfo", "100644,"+ocGit(t, dir, "hash-object", "-w", "upper")+",A.txt")
	ocGit(t, dir, "commit", "-qm", "twins")
	_, ws := etWorkspace(t, dir, "ef", true, "HEAD")
	if got, want := etTree(t, ws.Path, "HEAD"), etTree(t, dir, "HEAD"); got != want {
		t.Fatalf("дерево снимка %s, базы %s", got, want)
	}
}

// efCommit — три способа закоммитить файл по имени; каждый возвращает каталог и коммит.
var efCommit = map[string]func(dir, name, body string) (where, sha string, err error){
	"заморозка": func(dir, name, body string) (string, string, error) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			return "", "", err
		}
		_, sha, err := NewRepo(dir).PrepareFrozenBase(context.Background(), "ef", "HEAD", []string{name})
		return dir, sha, err
	},
	"CommitFiles": func(dir, name, body string) (string, string, error) {
		sha, _, err := NewRepo(dir).CommitFiles(context.Background(), CommitFilesOptions{
			TaskID: "ef", Name: "f", Parent: "HEAD", Files: map[string][]byte{name: []byte(body)}, Message: "m",
		})
		return dir, sha, err
	},
}

// efSnapshot — снимок задачи, где файл name взят из коммита, знающего его под этим именем.
func efSnapshot(t *testing.T, dir, name, body string) (string, string, error) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "body")
	ocWrite(t, src, body, 0o644)
	blob := ocGit(t, dir, "hash-object", "-w", src)
	index := filepath.Join(t.TempDir(), "index")
	t.Setenv("GIT_INDEX_FILE", index)
	ocGit(t, dir, "update-index", "--add", "--cacheinfo", "100644,"+blob+","+name)
	overlay := ocGit(t, dir, "commit-tree", "-m", "o", ocGit(t, dir, "write-tree"))
	if err := os.Unsetenv("GIT_INDEX_FILE"); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "snap")
	sha, err := NewRepo(dir).TaskSnapshot(context.Background(), dst, "HEAD", overlay, []string{name})
	return dst, sha, err
}

func efEach(t *testing.T, check func(t *testing.T, commit func(dir, name, body string) (string, string, error))) {
	t.Helper()
	for kind, commit := range efCommit {
		t.Run(kind, func(t *testing.T) { check(t, commit) })
	}
	t.Run("снимок задачи", func(t *testing.T) {
		check(t, func(dir, name, body string) (string, string, error) { return efSnapshot(t, dir, name, body) })
	})
}

// Сценарий «Имя ведёт через ссылку».
func TestNamedFileThroughSymlink(t *testing.T) {
	efEach(t, func(t *testing.T, commit func(dir, name, body string) (string, string, error)) {
		ocUserConfig(t, "")
		dir := ocRepo(t, map[string]string{"real/calc.txt": "слабый\n"})
		if err := os.Symlink("real/calc.txt", filepath.Join(dir, "calc_test.go")); err != nil {
			t.Fatal(err)
		}
		ocGit(t, dir, "add", "-A")
		ocGit(t, dir, "commit", "-qm", "ln")
		where, sha, err := commit(dir, "calc_test.go", "строгий\n")
		if err != nil {
			t.Fatal(err)
		}
		if got := ocGit(t, where, "show", sha+":real/calc.txt"); got != "строгий" {
			t.Errorf("real/calc.txt в коммите: %q", got)
		}
		if got := ocGit(t, where, "ls-tree", sha, "calc_test.go"); !strings.HasPrefix(got, "120000 ") {
			t.Errorf("ссылка в коммите: %q", got)
		}
	})
}

// Сценарий «Другой регистр имени».
func TestNamedFileInOtherCase(t *testing.T) {
	if !etFoldsCase(t, t.TempDir()) {
		t.Skip("файловая система различает регистр")
	}
	efEach(t, func(t *testing.T, commit func(dir, name, body string) (string, string, error)) {
		ocUserConfig(t, "")
		dir := ocRepo(t, map[string]string{"calc_test.go": "слабый\n"})
		_, sha, err := commit(dir, "Calc_test.go", "строгий\n")
		if err == nil || !strings.Contains(err.Error(), "Calc_test.go") {
			t.Fatalf("ожидали ошибку с именем файла, получили коммит %q, %v", sha, err)
		}
	})
}
