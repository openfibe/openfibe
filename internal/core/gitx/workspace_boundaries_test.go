package gitx_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Замороженные тесты change'а workspace-boundaries: git рабочей копии не выходит
// в репозиторий пользователя, что бы ни случилось с .git внутри копии. Префикс wb.

// wbSetup — репозиторий пользователя с неотслеживаемым notes.txt и рабочая копия в нём.
func wbSetup(t *testing.T, isolated bool) (root string, ws *gitx.Workspace) {
	t.Helper()
	repo, root := xfRepo(t)
	ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{
		TaskID: "wb", Name: "c1", BaseCommit: "HEAD", IsolatedSnapshot: isolated,
	})
	if err != nil {
		t.Fatal(err)
	}
	wbWrite(t, filepath.Join(root, "notes.txt"), "заметки пользователя\n")
	return root, ws
}

func wbWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// wbDropGit удаляет .git рабочей копии (файл связанной копии или каталог снимка).
func wbDropGit(t *testing.T, ws *gitx.Workspace) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(ws.Path, ".git")); err != nil {
		t.Fatal(err)
	}
}

// wbUserUntouched — в репозитории пользователя ровно один неотслеживаемый notes.txt,
// индекс не тронут.
func wbUserUntouched(t *testing.T, root string) {
	t.Helper()
	if got := xfGit(t, root, "status", "--porcelain"); got != "?? notes.txt" {
		t.Fatalf("репозиторий пользователя изменён:\n%s", got)
	}
}

// wbWantOwnDiff — патч содержит только правку a.txt.
func wbWantOwnDiff(t *testing.T, ws *gitx.Workspace) {
	t.Helper()
	d, err := ws.Diff(context.Background())
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if !strings.Contains(d.Patch, "+правка кандидата") {
		t.Fatalf("в патче нет правки кандидата:\n%s", d.Patch)
	}
	if strings.Contains(d.Patch, "notes.txt") {
		t.Fatalf("в патч попал файл пользователя:\n%s", d.Patch)
	}
	if !slices.Equal(d.SourceFiles, []string{"a.txt"}) {
		t.Fatalf("SourceFiles: %v", d.SourceFiles)
	}
}

func wbWantLost(t *testing.T, ws *gitx.Workspace) {
	t.Helper()
	d, err := ws.Diff(context.Background())
	if !errors.Is(err, gitx.ErrWorkspaceLost) {
		t.Fatalf("Diff: ожидали ErrWorkspaceLost, получили %v; патч:\n%s", err, d.Patch)
	}
}

func TestWorkspaceDiffWithoutGitFile(t *testing.T) {
	root, ws := wbSetup(t, false)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	wbDropGit(t, ws)
	wbWantOwnDiff(t, ws)
	wbUserUntouched(t, root)
}

func TestWorkspaceDiffGitFilePointsToUserRepo(t *testing.T) {
	root, ws := wbSetup(t, false)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	wbWrite(t, filepath.Join(ws.Path, ".git"), "gitdir: "+filepath.Join(root, ".git")+"\n")
	wbWantOwnDiff(t, ws)
	wbUserUntouched(t, root)
}

func TestWorkspaceDiffOwnRepoInsteadOfGitFile(t *testing.T) {
	root, ws := wbSetup(t, false)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	wbDropGit(t, ws)
	xfGit(t, ws.Path, "init", "-q", "-b", "main")
	xfGit(t, ws.Path, "add", "-A")
	xfGit(t, ws.Path, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "свой")
	wbWantOwnDiff(t, ws)
	wbUserUntouched(t, root)
}

func TestWorkspaceChangesAndReadStagedWithoutGitFile(t *testing.T) {
	root, ws := wbSetup(t, false)
	wbWrite(t, filepath.Join(ws.Path, "x_test.go"), "package x\n")
	wbDropGit(t, ws)
	ch, err := ws.ChangesSince(context.Background(), ws.BaseCommit)
	if err != nil {
		t.Fatalf("ChangesSince: %v", err)
	}
	if !slices.Equal(ch.Added, []string{"x_test.go"}) || len(ch.Modified)+len(ch.Deleted) != 0 {
		t.Fatalf("перечень изменений: %+v", ch)
	}
	data, err := ws.ReadStaged(context.Background(), "x_test.go")
	if err != nil || string(data) != "package x\n" {
		t.Fatalf("ReadStaged: %q, %v", data, err)
	}
	wbUserUntouched(t, root)
}

func TestWorkspaceLostAfterPrune(t *testing.T) {
	root, ws := wbSetup(t, false)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	wbDropGit(t, ws)
	xfGit(t, root, "worktree", "prune")
	wbWantLost(t, ws)
	if _, err := ws.ChangesSince(context.Background(), ws.BaseCommit); !errors.Is(err, gitx.ErrWorkspaceLost) {
		t.Fatalf("ChangesSince: ожидали ErrWorkspaceLost, получили %v", err)
	}
	if _, err := ws.ReadStaged(context.Background(), "a.txt"); !errors.Is(err, gitx.ErrWorkspaceLost) {
		t.Fatalf("ReadStaged: ожидали ErrWorkspaceLost, получили %v", err)
	}
	wbUserUntouched(t, root)
}

func TestWorkspaceLostSnapshotWithoutGit(t *testing.T) {
	root, ws := wbSetup(t, true)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	wbWantOwnDiff(t, ws)
	wbDropGit(t, ws)
	wbWantLost(t, ws)
	wbUserUntouched(t, root)
}

func TestWorkspaceLostDirectoryRemoved(t *testing.T) {
	root, ws := wbSetup(t, false)
	if err := os.RemoveAll(ws.Path); err != nil {
		t.Fatal(err)
	}
	wbWantLost(t, ws)
	wbUserUntouched(t, root)
}
