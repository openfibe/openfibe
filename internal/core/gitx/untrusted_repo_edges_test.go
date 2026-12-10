package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а untrusted-repo-edges.

// urLink — репозиторий, в коммите которого link ведёт на target.
func urLink(t *testing.T, link, target string) string {
	t.Helper()
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"x.go": "package x\n"})
	full := filepath.Join(dir, link)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
	ocGit(t, dir, "add", "-A", "-f")
	ocGit(t, dir, "commit", "-qm", "ln")
	return dir
}

// urCreate — все операции, которые заводят рабочую копию под .fibe/wt.
var urCreate = map[string]func(r *Repo) error{
	"рабочая копия": func(r *Repo) error {
		_, err := r.CreateWorkspace(context.Background(), WorkspaceOptions{TaskID: "t", Name: "c1", BaseCommit: "HEAD"})
		return err
	},
	"снимок": func(r *Repo) error {
		_, err := r.CreateWorkspace(context.Background(), WorkspaceOptions{TaskID: "t", Name: "c1", BaseCommit: "HEAD", IsolatedSnapshot: true})
		return err
	},
	"заморозка": func(r *Repo) error {
		_, _, err := r.PrepareFrozenBase(context.Background(), "t", "HEAD", []string{"x.go"})
		return err
	},
	"CommitFiles": func(r *Repo) error {
		_, _, err := r.CommitFiles(context.Background(), CommitFilesOptions{
			TaskID: "t", Name: "c1", Parent: "HEAD", Files: map[string][]byte{"y.go": []byte("package x\n")}, Message: "m",
		})
		return err
	},
	"ветка": func(r *Repo) error {
		_, _, err := r.CreateResultBranch(context.Background(), ResultBranchOptions{TaskID: "t", BaseCommit: "HEAD", FrozenBase: "HEAD", CommitMsg: "m"})
		return err
	},
}

// urVictim — чужой каталог с подкаталогами, которые занял бы fibe.
func urVictim(t *testing.T) string {
	t.Helper()
	victim := t.TempDir()
	for _, name := range []string{"t-c1", "t-frozenbase", "t-result", "wt/t-c1", "wt/t-frozenbase", "wt/t-result"} {
		ocWrite(t, filepath.Join(urMkdir(t, filepath.Join(victim, name)), "keep"), "чужое\n", 0o644)
	}
	return victim
}

func urMkdir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func urFiles(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, _ os.DirEntry, err error) error {
		out = append(out, strings.TrimPrefix(p, dir))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, "\n")
}

// Сценарий «Ссылка в коммите».
func TestTrackedFibeLinkIsRefused(t *testing.T) {
	for _, link := range []string{".fibe", ".fibe/wt", ".fibe/runs", ".fibe/runs/t/c1.patch"} {
		for name, create := range urCreate {
			t.Run(link+"/"+name, func(t *testing.T) {
				victim := urVictim(t)
				dir := urLink(t, link, victim)
				before := urFiles(t, victim)
				if err := create(NewRepo(dir)); err == nil || !strings.Contains(err.Error(), link) {
					t.Errorf("ожидали отказ с именем ссылки, получили %v", err)
				}
				if after := urFiles(t, victim); after != before {
					t.Errorf("чужой каталог изменён:\n%s\nбыло:\n%s", after, before)
				}
			})
		}
	}
}

// Сценарий «Ссылка в коммите», запуск из подкаталога и имя в другом регистре.
func TestTrackedFibeLinkFromSubdirAndOtherCase(t *testing.T) {
	victim := urVictim(t)
	dir := urLink(t, "Sub/.fibe/wt", victim)
	if err := urCreate["рабочая копия"](NewRepo(filepath.Join(dir, "Sub"))); err == nil {
		t.Error("из подкаталога: ожидали отказ")
	}
	if !etFoldsCase(t, t.TempDir()) {
		return
	}
	dir = urLink(t, ".FIBE/WT", victim)
	if err := urCreate["рабочая копия"](NewRepo(dir)); err == nil {
		t.Error("другой регистр: ожидали отказ")
	}
}

// Сценарий «Подмодуль в коммите».
func TestTrackedFibeSubmoduleIsRefused(t *testing.T) {
	victim := urVictim(t)
	sub := urLink(t, "wt", victim)
	dir := ocRepo(t, map[string]string{"x.go": "package x\n"})
	ocGit(t, dir, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", "-f", sub, ".fibe")
	ocGit(t, dir, "commit", "-qm", "sub")
	if err := urCreate["рабочая копия"](NewRepo(dir)); err == nil || !strings.Contains(err.Error(), ".fibe") {
		t.Errorf("ожидали отказ, получили %v", err)
	}
}

// Сценарии «Ссылка самого пользователя» и «Ссылки на диске уже нет».
func TestUntrackedFibeLinkWorks(t *testing.T) {
	ocUserConfig(t, "")
	own := t.TempDir()
	dir := ocRepo(t, map[string]string{"x.go": "package x\n"})
	if err := os.Symlink(own, filepath.Join(dir, ".fibe")); err != nil {
		t.Fatal(err)
	}
	if err := urCreate["рабочая копия"](NewRepo(dir)); err != nil {
		t.Errorf("ссылка пользователя: %v", err)
	}
	if _, err := os.Stat(filepath.Join(own, "wt", "t-c1", "x.go")); err != nil {
		t.Error(err)
	}

	dir = urLink(t, ".fibe/wt", urVictim(t))
	if err := os.Remove(filepath.Join(dir, ".fibe", "wt")); err != nil {
		t.Fatal(err)
	}
	if err := urCreate["рабочая копия"](NewRepo(dir)); err != nil {
		t.Errorf("ссылка убрана с диска: %v", err)
	}
}

// Сценарий «Названный файл ведёт в .git».
func TestNamedFileIntoGitDirIsRefused(t *testing.T) {
	for _, link := range []string{".git", ".GIT"} {
		t.Run(link, func(t *testing.T) {
			efEach(t, func(t *testing.T, commit func(dir, name, body string) (string, string, error)) {
				other := ocRepo(t, map[string]string{"y.go": "package y\n"})
				index := filepath.Join(other, ".git", "index")
				before, err := os.ReadFile(index)
				if err != nil {
					t.Fatal(err)
				}
				dir := nwoRepo(t, "x_test.go", link, "x_test.go")
				_, _, err = commit(dir, "x_test.go", "gitdir: "+filepath.Join(other, ".git")+"\n")
				if err == nil || !strings.Contains(err.Error(), "x_test.go") {
					t.Errorf("ожидали отказ с именем файла, получили %v", err)
				}
				if after, rErr := os.ReadFile(index); rErr != nil || string(after) != string(before) {
					t.Errorf("индекс чужого репозитория изменён: %v", rErr)
				}
			})
		})
	}
}

// Сценарий «Фильтр выключен у пользователя, и кандидат снял правило».
func TestSnapshotRefusesDisabledFilterWithDroppedRule(t *testing.T) {
	for name, file := range map[string]string{"новый файл": "n.dat", "изменённый": "a.dat"} {
		t.Run(name, func(t *testing.T) {
			dir := ehRepo(t, true, false)
			ocWrite(t, filepath.Join(dir, ".git", "info", "attributes"), "* !filter\n", 0o644)
			_, ws := etWorkspace(t, dir, "ur", true, "HEAD")
			if err := os.Remove(filepath.Join(ws.Path, ".gitattributes")); err != nil {
				t.Fatal(err)
			}
			ocWrite(t, filepath.Join(ws.Path, file), "secret\n", 0o644)
			ejRefused(t, ws, ".dat")
		})
	}
}
