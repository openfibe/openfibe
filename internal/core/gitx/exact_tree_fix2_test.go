package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а exact-candidate-tree, круг fix2 (ревью 7730a3f).

// egRepo — репозиторий с фильтром только в .git/config: в коммите прописные
// буквы, на диске строчные. z.dat раскладывается дольше секунды, поэтому к первой
// команде после раскладки a.dat уже старый, и git верит времени из индекса.
func egRepo(t *testing.T) string {
	t.Helper()
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"x.go": "package x\n"})
	ocGit(t, dir, "config", "filter.up.clean", "tr a-z A-Z")
	ocGit(t, dir, "config", "filter.up.smudge", "case %f in z*) sleep 1.3;; esac; tr A-Z a-z")
	ocGit(t, dir, "config", "filter.up.required", "true")
	ocWrite(t, filepath.Join(dir, ".gitattributes"), "*.dat filter=up\n", 0o644)
	ocWrite(t, filepath.Join(dir, "a.dat"), "one\n", 0o644)
	ocWrite(t, filepath.Join(dir, "z.dat"), "two\n", 0o644)
	ocGit(t, dir, "add", "-A")
	ocGit(t, dir, "commit", "-qm", "filter")
	if got := ocGit(t, dir, "show", "HEAD:a.dat"); got != "ONE" {
		t.Fatalf("фильтр не сработал: %q", got)
	}
	return dir
}

// egExpanded — оба файла под фильтром в коммите HEAD развёрнуты.
func egExpanded(t *testing.T, dir string) {
	t.Helper()
	for name, want := range map[string]string{"a.dat": "one", "z.dat": "two"} {
		if got := ocGit(t, dir, "show", "HEAD:"+name); got != want {
			t.Errorf("%s в коммите снимка: %q, ожидали %q", name, got, want)
		}
	}
}

// Сценарий «Фильтр только в настройках репозитория, раскладка дольше секунды».
func TestSlowSnapshotKeepsLocalFilter(t *testing.T) {
	dir := egRepo(t)
	snap := filepath.Join(t.TempDir(), "snap")
	if _, err := NewRepo(dir).TaskSnapshot(context.Background(), snap, "HEAD", "HEAD", nil); err != nil {
		t.Fatal(err)
	}
	egExpanded(t, snap)
	if names, err := filepath.Glob(filepath.Join(snap, ".git", "index*")); err != nil || len(names) != 1 {
		t.Errorf("индексы в снимке: %q, %v", names, err)
	}
	_, ws := etWorkspace(t, snap, "eg", true, "HEAD")
	if got, err := os.ReadFile(filepath.Join(ws.Path, "a.dat")); err != nil || string(got) != "one\n" {
		t.Errorf("a.dat у кандидата: %q, %v", got, err)
	}
}

// Сценарий «Правка файла, чей фильтр снимок не знает».
func TestSlowSnapshotLocalFilterEdit(t *testing.T) {
	dir := egRepo(t)
	repo, ws := etWorkspace(t, dir, "eg", true, "HEAD")
	egExpanded(t, ws.Path)
	ocWrite(t, filepath.Join(ws.Path, "a.dat"), "one\nsecret\n", 0o644)
	diff := etDiff(t, ws)
	if !strings.Contains(diff.Patch, "a.dat") {
		t.Fatalf("правки нет в патче:\n%s", diff.Patch)
	}
	branch, _, err := repo.CreateResultBranch(context.Background(), ResultBranchOptions{
		TaskID: "eg", BaseCommit: "HEAD", FrozenBase: "HEAD", WinnerPatch: diff.Patch, CommitMsg: "m",
	})
	if err == nil {
		t.Errorf("ветка %s создана, a.dat в ней: %q", branch, ocGit(t, dir, "show", branch+":a.dat"))
	}
	if got := ocGit(t, dir, "branch", "--list", "fibe/*"); got != "" {
		t.Errorf("осталась ветка %q", got)
	}
}
