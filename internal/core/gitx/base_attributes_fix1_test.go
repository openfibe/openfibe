package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Замороженные тесты круга fix1 change'а diff-base-attributes (ревью 02b5f1d): с
// атрибутами из базы содержимое патча берётся из индекса, а не из файлов на диске.

// bfDiff правит копию файлами, записанными час назад: только что записанный файл git
// перепроверяет сам, и ошибка не видна. Затем собирает ветку и сверяет её с индексом.
func bfDiff(t *testing.T, dir, id string, isolated bool, edits map[string]string, commit bool) DiffInfo {
	t.Helper()
	ctx := context.Background()
	repo := NewRepo(dir)
	base := ocGit(t, dir, "rev-parse", "HEAD")
	ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: id, Name: "c1", BaseCommit: base, IsolatedSnapshot: isolated})
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	for p, body := range edits {
		full := filepath.Join(ws.Path, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		ocWrite(t, full, body, 0o644)
		if err := os.Chtimes(full, past, past); err != nil {
			t.Fatal(err)
		}
	}
	if commit {
		ocGit(t, ws.Path, "add", "-A")
		ocGit(t, ws.Path, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "своё")
	}
	diff, err := ws.Diff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.CreateResultBranch(ctx, ResultBranchOptions{TaskID: id, BaseCommit: base, FrozenBase: base, WinnerPatch: diff.Patch, CommitMsg: "m"}); err != nil {
		t.Fatalf("%s: ветка: %v\n%s", id, err, diff.Patch)
	}
	for p := range edits {
		if want, got := ocGit(t, ws.Path, "rev-parse", ":"+p), ocGit(t, dir, "rev-parse", "fibe/"+id+":"+p); got != want {
			t.Errorf("%s: %s в ветке не совпадает с индексом копии", id, p)
		}
	}
	return diff
}

// bfKinds — виды копий. Репозиторий у каждой свой: объект, оставленный связанной
// копией, git apply взял бы готовым и неверный патч снимка не заметил бы.
var bfKinds = map[string]bool{"linked": false, "snapshot": true}

// Сценарий «Кандидат сменил переводы строк» и обратный ему.
func TestDiffTakesContentFromIndex(t *testing.T) {
	for _, tc := range []struct {
		name, base, attrs, body string
		lines                   int
	}{
		{"crlf", "a\nb\nc\nd\n", "*.bat text eol=crlf\n", "a\r\nb\r\nc\r\nd\r\ne\r\n", 2},
		// В базе CRLF: индекс нормализован, и судья должен видеть замену всех строк.
		{"lf", "a\r\nb\r\nc\r\n", "*.bat text eol=lf\n", "a\r\nb\r\nc\r\nd\r\n", 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ocUserConfig(t, "")
			for id, isolated := range bfKinds {
				dir := ocRepo(t, map[string]string{"run.bat": tc.base})
				diff := bfDiff(t, dir, id, isolated, map[string]string{".gitattributes": tc.attrs, "run.bat": tc.body}, false)
				if diff.DiffLines != tc.lines {
					t.Errorf("%s: DiffLines = %d, ожидали %d:\n%q", id, diff.DiffLines, tc.lines, diff.Patch)
				}
				for _, l := range strings.Split(diff.Patch, "\n") {
					if strings.HasPrefix(l, "+") && strings.HasSuffix(l, "\r") {
						t.Errorf("%s: в добавленной строке CR с диска: %q", id, l)
					}
				}
			}
		})
	}
}

// Сценарий «Кандидат добавил фильтр». В снимке такой файл — отказ
// (exact_tree_fix3_test.go).
func TestDiffAppliesCandidateFilter(t *testing.T) {
	ocUserConfig(t, "[filter \"up\"]\n\tclean = tr a-z A-Z\n\tsmudge = cat\n")
	dir := ocRepo(t, map[string]string{"a.txt": "a\n"})
	bfDiff(t, dir, "linked", false, map[string]string{".gitattributes": "*.dat filter=up\n", "x.dat": "abc\x00def\n"}, false)
}

// Сценарий «Кандидат закоммитил свои атрибуты», файл в подкаталоге.
func TestDiffIgnoresCommittedAttributes(t *testing.T) {
	ocUserConfig(t, "")
	for id, isolated := range bfKinds {
		dir := ocRepo(t, map[string]string{"a.txt": "a\n"})
		diff := bfDiff(t, dir, id, isolated, map[string]string{
			".gitattributes": "*.go -diff\n", "pkg/a.go": "package a\n\nfunc hidden() {}\n",
		}, true)
		if diff.DiffLines != 4 || !strings.Contains(diff.Patch, "\n+func hidden() {}\n") {
			t.Errorf("%s: DiffLines = %d, код скрыт:\n%s", id, diff.DiffLines, diff.Patch)
		}
	}
}

// Сценарий «Файл скрыл сам репозиторий»: в счёт строк он не входит.
func TestDiffLinesRespectBaseAttributes(t *testing.T) {
	ocUserConfig(t, "")
	for id, isolated := range bfKinds {
		dir := ocRepo(t, map[string]string{"go.sum": "a v1 h1:x=\n", ".gitattributes": "go.sum -diff\n"})
		diff := bfDiff(t, dir, id, isolated, map[string]string{"go.sum": "a v1 h1:x=\nb v1 h1:y=\n"}, false)
		if diff.DiffLines != 0 || !strings.Contains(diff.Patch, "GIT binary patch") {
			t.Errorf("%s: DiffLines = %d:\n%s", id, diff.DiffLines, diff.Patch)
		}
	}
}
