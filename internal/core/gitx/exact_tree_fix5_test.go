package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а exact-candidate-tree, круг fix5 (ревью fa8e49d).

// ejRawRepo — a.dat закоммичен до включения фильтра и лежит в коммите
// необработанным, crlf.txt — с CRLF под text.
func ejRawRepo(t *testing.T) string {
	t.Helper()
	ocUserConfig(t, ehUser)
	dir := ocRepo(t, map[string]string{"a.dat": "One\n", "crlf.txt": "a\r\nb\r\n", "x.go": "package x\n"})
	ocWrite(t, filepath.Join(dir, ".gitattributes"), "*.dat filter=up\n*.txt text\n", 0o644)
	ocGit(t, dir, "add", ".gitattributes")
	ocGit(t, dir, "commit", "-qm", "attrs")
	ocUserConfig(t, ehUser+"[filter \"up\"]\n\tclean = tr a-z A-Z\n\tsmudge = cat\n")
	return dir
}

// Сценарий «Файл закоммичен до включения фильтра».
func TestSnapshotRawFileUnderFilterIsNotAnEdit(t *testing.T) {
	for name, task := range map[string]bool{"снимок": false, "снимок из снимка задачи": true} {
		t.Run(name, func(t *testing.T) {
			dir := ejRawRepo(t)
			if task {
				snap := filepath.Join(t.TempDir(), "repo")
				if _, err := NewRepo(dir).TaskSnapshot(context.Background(), snap, "HEAD", "HEAD", nil); err != nil {
					t.Fatal(err)
				}
				dir = snap
			}
			repo, ws := etWorkspace(t, dir, "ej", true, "HEAD")
			ocWrite(t, filepath.Join(ws.Path, "x.go"), "package x\n\nvar a = 1\n", 0o644)
			diff := etDiff(t, ws)
			if strings.Contains(diff.Patch, "a.dat") || strings.Contains(diff.Patch, "crlf.txt") {
				t.Errorf("в патче файл, который кандидат не трогал:\n%s", diff.Patch)
			}
			before := ocGit(t, dir, "rev-parse", "HEAD:a.dat")
			branch, _, err := repo.CreateResultBranch(context.Background(), ResultBranchOptions{
				TaskID: "ej", BaseCommit: "HEAD", FrozenBase: "HEAD", WinnerPatch: diff.Patch, CommitMsg: "m",
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := ocGit(t, dir, "diff", "--name-only", "HEAD", branch); got != "x.go" {
				t.Errorf("изменены в ветке: %q", got)
			}
			if got := ocGit(t, dir, "rev-parse", branch+":a.dat"); got != before {
				t.Error("a.dat в ветке изменился")
			}
		})
	}
}

// База снимка — точная копия и с необработанным файлом, и с CRLF под text.
func TestSnapshotKeepsCRLFBesideRawFile(t *testing.T) {
	dir := ejRawRepo(t)
	_, ws := etWorkspace(t, dir, "ej", true, "HEAD")
	if got, want := etTree(t, ws.Path, "HEAD"), etTree(t, dir, "HEAD"); got != want {
		t.Errorf("дерево снимка %s, базы %s", got, want)
	}
}

// Сценарии «Нетронутый файл с CRLF под text» и «Правка только в режиме или
// переводах строк»: нетронутого файла в патче нет, настоящая правка остаётся.
func TestSnapshotKeepsRealEditOfCRLF(t *testing.T) {
	for name, init := range map[string][]string{"sha1": nil, "sha256": {"--object-format=sha256"}} {
		t.Run(name, func(t *testing.T) {
			ocUserConfig(t, ehUser)
			dir := etRepo(t, init...)
			for _, f := range []string{"same.txt", "mode.txt", "lf.txt", "a\tb.txt"} {
				ocWrite(t, filepath.Join(dir, f), "1\r\n2\r\n", 0o644)
			}
			ocGit(t, dir, "add", "-A")
			ocGit(t, dir, "commit", "-qm", "crlf")
			ocWrite(t, filepath.Join(dir, ".gitattributes"), "*.txt text\n", 0o644)
			ocGit(t, dir, "add", ".gitattributes")
			ocGit(t, dir, "commit", "-qm", "attrs")
			_, ws := etWorkspace(t, dir, "ej", true, "HEAD")
			if err := os.Chmod(filepath.Join(ws.Path, "mode.txt"), 0o755); err != nil {
				t.Fatal(err)
			}
			ocWrite(t, filepath.Join(ws.Path, "lf.txt"), "1\n2\n", 0o644)
			diff := etDiff(t, ws)
			if strings.Contains(diff.Patch, "same.txt") || strings.Contains(diff.Patch, "b.txt") {
				t.Errorf("в патче нетронутый файл:\n%s", diff.Patch)
			}
			if !strings.Contains(diff.Patch, "new mode 100755") || strings.Contains(diff.Patch, "+++ b/mode.txt") {
				t.Errorf("у mode.txt должна остаться только смена режима:\n%s", diff.Patch)
			}
			if !strings.Contains(diff.Patch, "+++ b/lf.txt") {
				t.Errorf("правка переводов строк потеряна:\n%s", diff.Patch)
			}
			if again := etDiff(t, ws); again.Patch != diff.Patch {
				t.Errorf("второй Diff дал другой патч:\n%s", again.Patch)
			}
		})
	}
}

func ejRefused(t *testing.T, ws *Workspace, file string) {
	t.Helper()
	diff, err := ws.Diff(context.Background())
	if !errors.Is(err, ErrDiffFailed) || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), `"up"`) {
		t.Errorf("ожидали отказ с именами файла и фильтра, получили %v, патч:\n%s", err, diff.Patch)
	}
}

// Сценарий «Кандидат снял правило фильтра».
func TestSnapshotRefusesWhenCandidateDropsRule(t *testing.T) {
	for where, global := range map[string]bool{"общий фильтр": true, "фильтр в .git/config": false} {
		for name, file := range map[string]string{"новый файл": "n.dat", "изменённый": "a.dat"} {
			t.Run(where+"/"+name, func(t *testing.T) {
				dir := ehRepo(t, global, false)
				_, ws := etWorkspace(t, dir, "ej", true, "HEAD")
				if err := os.Remove(filepath.Join(ws.Path, ".gitattributes")); err != nil {
					t.Fatal(err)
				}
				ocWrite(t, filepath.Join(ws.Path, file), "secret\n", 0o644)
				// Имя файла не сверяем: git мог перечитать и соседний файл.
				ejRefused(t, ws, ".dat")
			})
		}
	}
}

// Сценарий «Фильтр выключен только у пользователя».
func TestSnapshotRefusesFilterDisabledByUser(t *testing.T) {
	for _, off := range []string{"* !filter\n", "* -filter\n"} {
		for name, file := range map[string]string{"новый файл": "n.dat", "изменённый": "a.dat"} {
			t.Run(strings.TrimSpace(off)+"/"+name, func(t *testing.T) {
				dir := ehRepo(t, true, false)
				ocWrite(t, filepath.Join(dir, ".git", "info", "attributes"), off, 0o644)
				_, ws := etWorkspace(t, dir, "ej", true, "HEAD")
				ocWrite(t, filepath.Join(ws.Path, file), "secret\n", 0o644)
				ejRefused(t, ws, file)
			})
		}
	}
}
