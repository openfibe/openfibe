package gitx

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Замороженные тесты change'а exact-candidate-tree: снимок равен дереву базового
// коммита, ветка результата — дереву кандидата.

const (
	etSub1 = "1111111111111111111111111111111111111111"
	etSub2 = "2222222222222222222222222222222222222222"
)

// etRepo — репозиторий, дерево которого git archive и git add -A не передают точно:
// отслеживаемый файл под .gitignore, export-ignore, export-subst, CRLF, ссылка,
// исполняемый файл и подмодуль с ignore = all.
func etRepo(t *testing.T, initArgs ...string) string {
	t.Helper()
	dir := t.TempDir()
	ocGit(t, dir, append([]string{"init", "-q", "-b", "main"}, initArgs...)...)
	for p, body := range map[string]string{
		".gitignore":     "*.gen\n",
		".gitattributes": "docs export-ignore\nversion.txt export-subst\n",
		".gitmodules":    "[submodule \"lib\"]\n\tpath = lib\n\turl = ./lib\n\tignore = all\n",
		"x.go":           "package x\n",
		"old.go":         "package x\n\nvar old = 1\n",
		"t.gen":          "gen\n",
		"crlf.txt":       "a\r\nb\r\n",
		"docs/d.md":      "doc\n",
		"version.txt":    "$Format:%H$\n",
	} {
		ocWrite(t, filepath.Join(dir, p), body, 0o644)
	}
	ocWrite(t, filepath.Join(dir, "run.sh"), "true\n", 0o755)
	if err := os.Symlink("x.go", filepath.Join(dir, "ln")); err != nil {
		t.Fatal(err)
	}
	ocGit(t, dir, "add", "-f", ".")
	if len(initArgs) == 0 {
		ocGit(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+etSub1+",lib")
	}
	ocGit(t, dir, "commit", "-qm", "base")
	return dir
}

func etWorkspace(t *testing.T, dir, id string, isolated bool, base string) (*Repo, *Workspace) {
	t.Helper()
	repo := NewRepo(dir)
	ws, err := repo.CreateWorkspace(context.Background(), WorkspaceOptions{TaskID: id, Name: "c1", BaseCommit: base, IsolatedSnapshot: isolated})
	if err != nil {
		t.Fatal(err)
	}
	return repo, ws
}

func etTree(t *testing.T, dir, rev string) string {
	t.Helper()
	return ocGit(t, dir, "rev-parse", rev+"^{tree}")
}

func etDiff(t *testing.T, ws *Workspace) DiffInfo {
	t.Helper()
	diff, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return diff
}

func TestSnapshotTreeEqualsBase(t *testing.T) {
	cases := map[string]struct {
		user, local string
		init        []string
	}{
		"plain":          {},
		"autocrlf-input": {user: "[core]\n\tautocrlf = input\n"},
		"autocrlf-local": {local: "true"},
		"sha256":         {init: []string{"--object-format=sha256"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ocUserConfig(t, "[user]\n\tname = t\n\temail = t@example.invalid\n"+c.user)
			dir := etRepo(t, c.init...)
			if c.local != "" {
				ocGit(t, dir, "config", "core.autocrlf", c.local)
			}
			_, ws := etWorkspace(t, dir, "et", true, "HEAD")
			if got, want := etTree(t, ws.Path, "HEAD"), etTree(t, dir, "HEAD"); got != want {
				t.Errorf("дерево снимка отличается от базового:\n%s", ocGit(t, ws.Path, "ls-tree", "-r", "HEAD"))
			}
			if n := ocGit(t, ws.Path, "rev-list", "--all", "--count"); n != "1" {
				t.Errorf("коммитов в снимке: %s", n)
			}
			if diff := etDiff(t, ws); diff.Patch != "" {
				t.Errorf("патч нетронутого снимка:\n%s", diff.Patch)
			}
			if c.local == "true" {
				got, err := os.ReadFile(filepath.Join(ws.Path, "x.go"))
				if err != nil || string(got) != "package x\r\n" {
					t.Errorf("переводы строк x.go: %q, %v", got, err)
				}
			}
		})
	}
}

// Объекта, которого нет в базовом дереве, нет и в снимке.
func TestSnapshotHasOnlyBaseObjects(t *testing.T) {
	ocUserConfig(t, "[user]\n\tname = t\n\temail = t@example.invalid\n")
	dir := etRepo(t)
	base := ocGit(t, dir, "rev-parse", "HEAD")
	ocWrite(t, filepath.Join(dir, "x.go"), "package x\n\nvar secret = 1\n", 0o644)
	ocGit(t, dir, "commit", "-q", "-m", "будущее", "x.go")
	_, ws := etWorkspace(t, dir, "et", true, base)
	objects := ocGit(t, ws.Path, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)")
	for _, rev := range []string{base, "HEAD", "HEAD:x.go"} {
		if sha := ocGit(t, dir, "rev-parse", rev); strings.Contains(objects, sha) {
			t.Errorf("в снимке есть объект %s (%s)", rev, sha)
		}
	}
}

// etFilter — фильтр вроде git-lfs: содержимое лежит в служебном каталоге
// репозитория, в коммите — только ключ.
func etFilter(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	ocWrite(t, filepath.Join(bin, "clean.sh"), "#!/bin/sh\nd=\"$(git rev-parse --absolute-git-dir)/store\"\nmkdir -p \"$d\"\ncat > \"$d/key\"\nprintf key\n", 0o755)
	ocWrite(t, filepath.Join(bin, "smudge.sh"), "#!/bin/sh\ncat \"$(git rev-parse --git-common-dir)/store/$(cat)\"\n", 0o755)
	return "[filter \"fk\"]\n\tclean = " + bin + "/clean.sh\n\tsmudge = " + bin + "/smudge.sh\n\trequired = true\n"
}

func TestSnapshotFilterOfUserRepo(t *testing.T) {
	const user = "[user]\n\tname = t\n\temail = t@example.invalid\n"
	for _, local := range []bool{false, true} {
		filter := etFilter(t)
		if local {
			ocUserConfig(t, user)
		} else {
			ocUserConfig(t, user+filter)
		}
		dir := t.TempDir()
		runGit(t, dir, "init", "-q")
		if local {
			cfg := filepath.Join(dir, ".git", "config")
			old, err := os.ReadFile(cfg)
			if err != nil {
				t.Fatal(err)
			}
			ocWrite(t, cfg, string(old)+filter, 0o644)
		}
		ocWrite(t, filepath.Join(dir, ".gitattributes"), "*.bin filter=fk\n", 0o644)
		ocWrite(t, filepath.Join(dir, "p.bin"), "payload\n", 0o644)
		ocWrite(t, filepath.Join(dir, "x.go"), "package x\n", 0o644)
		runGit(t, dir, "add", "-A")
		runGit(t, dir, "commit", "-qm", "base")
		if got := runGit(t, dir, "cat-file", "blob", "HEAD:p.bin"); got != "key" {
			t.Fatalf("фильтр не сработал: %q", got)
		}

		_, ws := etWorkspace(t, dir, "et", true, "HEAD")
		if got, err := os.ReadFile(filepath.Join(ws.Path, "p.bin")); err != nil || string(got) != "payload\n" {
			t.Errorf("local=%v: p.bin = %q, %v", local, got, err)
		}
		if !local && etTree(t, ws.Path, "HEAD") != etTree(t, dir, "HEAD") {
			t.Error("дерево снимка отличается от базового")
		}
		ocWrite(t, filepath.Join(ws.Path, "x.go"), "package x\n\nvar a = 1\n", 0o644)
		if diff := etDiff(t, ws); strings.Contains(diff.Patch, "p.bin") || !strings.Contains(diff.Patch, "+var a = 1") {
			t.Errorf("local=%v: патч:\n%s", local, diff.Patch)
		}
	}
}

// etEdits — правки кандидата, каждую из которых ветка обязана сохранить.
var etEdits = map[string]func(t *testing.T, ws string){
	"подмодуль": func(t *testing.T, ws string) {
		ocGit(t, ws, "update-index", "--cacheinfo", "160000,"+etSub2+",lib")
	},
	"файл под gitignore": func(t *testing.T, ws string) {
		ocWrite(t, filepath.Join(ws, "new.gen"), "new\n", 0o644)
		ocGit(t, ws, "add", "-f", "new.gen")
	},
	"отслеживаемый под gitignore": func(t *testing.T, ws string) {
		ocWrite(t, filepath.Join(ws, "t.gen"), "gen2\n", 0o644)
	},
	"CRLF": func(t *testing.T, ws string) {
		ocWrite(t, filepath.Join(ws, "crlf.txt"), "a\r\nb\r\nc\r\n", 0o644)
	},
	"export": func(t *testing.T, ws string) {
		ocWrite(t, filepath.Join(ws, "docs", "d.md"), "doc2\n", 0o644)
		ocWrite(t, filepath.Join(ws, "version.txt"), "$Format:%H$\nv2\n", 0o644)
	},
	"всё вместе": func(t *testing.T, ws string) {
		ocGit(t, ws, "update-index", "--cacheinfo", "160000,"+etSub2+",lib")
		ocWrite(t, filepath.Join(ws, "new.gen"), "new\n", 0o644)
		ocGit(t, ws, "add", "-f", "new.gen")
		ocWrite(t, filepath.Join(ws, "x.go"), "package x\n\nvar a = 1\n", 0o644)
		for _, p := range []string{"old.go", "ln"} {
			if err := os.Remove(filepath.Join(ws, p)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink("run.sh", filepath.Join(ws, "ln")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(ws, "run.sh"), 0o644); err != nil {
			t.Fatal(err)
		}
	},
}

func TestResultBranchEqualsCandidateTree(t *testing.T) {
	// Вид ссылки на подмодуль и пропуск подмодулей в диффе — настройки пользователя.
	ocUserConfig(t, "[user]\n\tname = t\n\temail = t@example.invalid\n[diff]\n\tsubmodule = log\n\tignoreSubmodules = all\n")
	for name, edit := range etEdits {
		for id, isolated := range bfKinds {
			t.Run(name+"/"+id, func(t *testing.T) {
				dir := etRepo(t)
				repo, ws := etWorkspace(t, dir, "et", isolated, "HEAD")
				edit(t, ws.Path)
				diff := etDiff(t, ws)
				patch := diff.Patch
				if strings.Contains(patch, "+Subproject") != slices.Contains(diff.SourceFiles, "lib") {
					t.Errorf("подмодуль в списке файлов: %q", diff.SourceFiles)
				}
				want := ocGit(t, ws.Path, "write-tree")
				if want == etTree(t, dir, "HEAD") {
					t.Fatal("правка кандидата не попала в его индекс")
				}
				branch, _, err := repo.CreateResultBranch(context.Background(), ResultBranchOptions{TaskID: "et", BaseCommit: "HEAD", WinnerPatch: patch})
				if err != nil {
					t.Fatalf("ветка: %v\n%s", err, patch)
				}
				if etTree(t, dir, branch) != want {
					t.Errorf("дерево ветки отличается от дерева кандидата:\n%s\nпатч:\n%s", ocGit(t, dir, "ls-tree", "-r", branch), patch)
				}
			})
		}
	}
}

func TestChangesSinceSeesSubmodule(t *testing.T) {
	ocUserConfig(t, "[user]\n\tname = t\n\temail = t@example.invalid\n[diff]\n\tignoreSubmodules = all\n")
	dir := etRepo(t)
	_, ws := etWorkspace(t, dir, "et", false, "HEAD")
	ocGit(t, ws.Path, "update-index", "--cacheinfo", "160000,"+etSub2+",lib")
	got, err := ws.ChangesSince(context.Background(), ws.BaseCommit)
	if err != nil || !slices.Equal(got.Modified, []string{"lib"}) {
		t.Errorf("изменения: %+v, %v", got, err)
	}
}

// Файлы, названные по имени, попадают в коммит и под .gitignore.
func TestNamedFilesIgnoreGitignore(t *testing.T) {
	ocUserConfig(t, "[user]\n\tname = t\n\temail = t@example.invalid\n")
	ctx := context.Background()
	dir := ocRepo(t, map[string]string{".gitignore": "*_test.go\ntestdata/\n"})
	head := ocGit(t, dir, "rev-parse", "HEAD")
	ocWrite(t, filepath.Join(dir, "sub", "a_test.go"), "package a\n", 0o644)
	ocWrite(t, filepath.Join(dir, "sub", "other_test.go"), "package a\n", 0o644)
	repo := NewRepo(dir)
	files := func(rev string) []string {
		return strings.Split(ocGit(t, dir, "diff", "--name-only", head, rev), "\n")
	}

	_, frozen, err := repo.PrepareFrozenBase(ctx, "et", "HEAD", []string{"sub/a_test.go"})
	if err != nil {
		t.Fatal(err)
	}
	if got := files(frozen); !slices.Equal(got, []string{"sub/a_test.go"}) {
		t.Errorf("замороженная база: %q", got)
	}

	sha, patch, err := repo.CommitFiles(ctx, CommitFilesOptions{TaskID: "et", Name: "author", Parent: head, Message: "m", Files: map[string][]byte{
		"sub/b_test.go": []byte("package a\n"), ":x.txt": []byte("x\n"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := files(sha); !slices.Equal(got, []string{":x.txt", "sub/b_test.go"}) || !strings.Contains(patch, "b/:x.txt") {
		t.Errorf("коммит файлов: %q\n%s", got, patch)
	}

	probe := "package a\r\n\n// зонд\n"
	branch, commits, err := repo.CreateResultBranch(ctx, ResultBranchOptions{
		TaskID: "et", BaseCommit: "HEAD", FrozenBase: frozen,
		WinnerPatch: "diff --git a/sub/a.go b/sub/a.go\n--- a/sub/a.go\n+++ b/sub/a.go\n@@ -5,3 +5,3 @@\n func f() {}\n \n-func g() {}\n+func g() { f() }\n",
		ProbeFiles:  map[string][]byte{"sub/fibe_probe_01_test.go": []byte(probe)},
	})
	if err != nil || commits != 2 {
		t.Fatalf("ветка: %d, %v", commits, err)
	}
	if got := files(branch); !slices.Equal(got, []string{"sub/a.go", "sub/a_test.go", "sub/fibe_probe_01_test.go"}) {
		t.Errorf("ветка: %q", got)
	}
	if got := ocGit(t, dir, "ls-tree", branch, "sub/fibe_probe_01_test.go"); !strings.HasPrefix(got, "100644 blob ") {
		t.Errorf("режим зонда: %q", got)
	}
	if got := ocGit(t, dir, "show", branch+":sub/fibe_probe_01_test.go"); got != strings.TrimSpace(probe) {
		t.Errorf("зонд: %q", got)
	}
}

// Файл, который git считает изменённым сам по себе, заморозке не мешает: коммита
// без замороженных тестов нет.
func TestFrozenBaseUnchangedWithDirtyCheckout(t *testing.T) {
	ocUserConfig(t, "[user]\n\tname = t\n\temail = t@example.invalid\n")
	dir := ocRepo(t, map[string]string{"w.txt": "a\r\nb\r\n", "a_test.go": "package a\n"})
	ocWrite(t, filepath.Join(dir, ".gitattributes"), "*.txt text\n", 0o644)
	ocGit(t, dir, "add", ".gitattributes")
	ocGit(t, dir, "commit", "-qm", "атрибуты")
	head := ocGit(t, dir, "rev-parse", "HEAD")
	base, frozen, err := NewRepo(dir).PrepareFrozenBase(context.Background(), "et", "HEAD", []string{"a_test.go"})
	if err != nil || base != head || frozen != head {
		t.Errorf("база %s, заморозка %s, HEAD %s: %v", base, frozen, head, err)
	}
}

func TestTaskSnapshotTreeIsExact(t *testing.T) {
	ocUserConfig(t, "[user]\n\tname = t\n\temail = t@example.invalid\n[core]\n\tautocrlf = input\n")
	dir := etRepo(t)
	base := ocGit(t, dir, "rev-parse", "HEAD")
	ocWrite(t, filepath.Join(dir, "x.go"), "package x\n\nvar fix = 1\n", 0o644)
	ocWrite(t, filepath.Join(dir, "in.gen"), "in\n", 0o644)
	ocGit(t, dir, "add", "-f", "x.go", "in.gen")
	ocGit(t, dir, "commit", "-qm", "fix")

	dst := filepath.Join(t.TempDir(), "snap")
	sha, err := NewRepo(dir).TaskSnapshot(context.Background(), dst, base, "HEAD", []string{"in.gen"})
	if err != nil {
		t.Fatal(err)
	}
	// Ожидаемое дерево: база и один файл из commit.
	ocGit(t, dir, "read-tree", base)
	ocGit(t, dir, "update-index", "--add", "--cacheinfo", "100644,"+ocGit(t, dir, "rev-parse", "HEAD:in.gen")+",in.gen")
	if got := etTree(t, dst, sha); got != ocGit(t, dir, "write-tree") {
		t.Errorf("дерево снимка задачи:\n%s", ocGit(t, dst, "ls-tree", "-r", sha))
	}
	if n := ocGit(t, dst, "rev-list", "--all", "--count"); n != "1" {
		t.Errorf("коммитов: %s", n)
	}
}
