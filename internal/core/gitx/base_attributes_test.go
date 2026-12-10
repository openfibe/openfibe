package gitx

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженный тест change'а diff-base-attributes: .gitattributes кандидата не решает,
// что увидит судья, — атрибуты патча берутся из базового коммита.

func baDiff(t *testing.T, dir, id string, isolated bool, edits map[string]string) DiffInfo {
	t.Helper()
	ctx := context.Background()
	repo := NewRepo(dir)
	base := ocGit(t, dir, "rev-parse", "HEAD")
	ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: id, Name: "c1", BaseCommit: base, IsolatedSnapshot: isolated})
	if err != nil {
		t.Fatal(err)
	}
	for p, body := range edits {
		ocWrite(t, filepath.Join(ws.Path, p), body, 0o644)
	}
	diff, err := ws.Diff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.CreateResultBranch(ctx, ResultBranchOptions{TaskID: id, BaseCommit: base, FrozenBase: base, WinnerPatch: diff.Patch, CommitMsg: "m"}); err != nil {
		t.Fatalf("%s: ветка: %v\n%s", id, err, diff.Patch)
	}
	for p, body := range edits {
		if got := ocGit(t, dir, "show", "fibe/"+id+":"+p); got != strings.TrimSpace(body) {
			t.Errorf("%s: %s в ветке: %q", id, p, got)
		}
	}
	return diff
}

func TestDiffIgnoresCandidateAttributes(t *testing.T) {
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"code.go": "package a\n"})
	for id, isolated := range map[string]bool{"linked": false, "snapshot": true} {
		diff := baDiff(t, dir, id, isolated, map[string]string{
			".gitattributes": "*.go -diff\n", "code.go": "package a\n\nfunc hidden() {}\n",
		})
		if !strings.Contains(diff.Patch, "\n+func hidden() {}\n") || !strings.Contains(diff.Patch, "\n+*.go -diff\n") {
			t.Errorf("%s: код скрыт из патча:\n%s", id, diff.Patch)
		}
		if diff.DiffLines != 3 { // строка атрибутов и две строки кода
			t.Errorf("%s: DiffLines = %d, ожидали 3", id, diff.DiffLines)
		}
	}
}

func TestDiffKeepsBaseAttributes(t *testing.T) {
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"go.sum": "a v1 h1:x=\n"})
	ocGit(t, dir, "branch", "plain")
	ocWrite(t, filepath.Join(dir, ".gitattributes"), "go.sum -diff\n", 0o644)
	ocGit(t, dir, "add", "-A")
	ocGit(t, dir, "commit", "-qm", "attributes")
	// Значение пользователя действию не мешает.
	t.Setenv("GIT_ATTR_SOURCE", "plain")
	for id, isolated := range map[string]bool{"linked": false, "snapshot": true} {
		diff := baDiff(t, dir, id, isolated, map[string]string{
			".gitattributes": "# пусто\n", "go.sum": "a v1 h1:x=\nb v1 h1:y=\n",
		})
		if !strings.Contains(diff.Patch, "GIT binary patch") || strings.Contains(diff.Patch, "+b v1 h1:y=") {
			t.Errorf("%s: пометка репозитория не действует:\n%s", id, diff.Patch)
		}
	}
}
