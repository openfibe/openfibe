package gitx

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// initChangesRepo создаёт базу с несколькими файлами и .gitignore и возвращает репозиторий и SHA базы.
func initChangesRepo(t *testing.T) (*Repo, string) {
	t.Helper()
	repo := initTestRepo(t)
	writeTestFile(t, filepath.Join(repo.Root, "a", "old.go"), "package a\n\nconst Old = 1\n")
	writeTestFile(t, filepath.Join(repo.Root, "b", "gone.go"), "package b\n\nconst Gone = 1\n")
	writeTestFile(t, filepath.Join(repo.Root, ".gitignore"), "ignored/\n")
	runGit(t, repo.Root, "add", "-A")
	runGit(t, repo.Root, "commit", "-qm", "base files")
	return repo, runGit(t, repo.Root, "rev-parse", "HEAD")
}

func TestWorkspaceChangesSinceClassifiesPaths(t *testing.T) {
	repo, base := initChangesRepo(t)
	ctx := context.Background()
	ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "chg", Name: "w", BaseCommit: base})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	defer func() { _ = ws.Cleanup(context.Background()) }()

	// Без изменений перечень пуст.
	ch, err := ws.ChangesSince(ctx, base)
	if err != nil {
		t.Fatalf("ChangesSince на чистой копии: %v", err)
	}
	if len(ch.Added) != 0 || len(ch.Modified) != 0 || len(ch.Deleted) != 0 {
		t.Fatalf("на чистой рабочей копии перечень должен быть пуст, получили %+v", ch)
	}

	// Изменён файл базы, удалён файл базы, переименован файл базы.
	writeTestFile(t, filepath.Join(ws.Path, "calc.go"), "package demo\n\nfunc Add(a, b int) int { return a + b }\n")
	if err := os.Remove(filepath.Join(ws.Path, "b", "gone.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(ws.Path, "a", "old.go"), filepath.Join(ws.Path, "a", "renamed.go")); err != nil {
		t.Fatal(err)
	}
	// Новый неотслеживаемый файл в новом каталоге, новый файл, закоммиченный в рабочей копии,
	// и файл под .gitignore.
	writeTestFile(t, filepath.Join(ws.Path, "zeta", "fresh.go"), "package zeta\n")
	writeTestFile(t, filepath.Join(ws.Path, "committed.go"), "package demo\n\nconst Committed = 1\n")
	runGit(t, ws.Path, "add", "committed.go")
	runGit(t, ws.Path, "commit", "-qm", "коммит агента")
	writeTestFile(t, filepath.Join(ws.Path, "ignored", "skip.go"), "package ignored\n")

	ch, err = ws.ChangesSince(ctx, base)
	if err != nil {
		t.Fatalf("ChangesSince: %v", err)
	}
	wantAdded := []string{"a/renamed.go", "committed.go", "zeta/fresh.go"}
	wantModified := []string{"calc.go"}
	wantDeleted := []string{"a/old.go", "b/gone.go"}
	if !reflect.DeepEqual(ch.Added, wantAdded) {
		t.Fatalf("Added: получили %v, ожидали %v (отсортированы, включая закоммиченное в копии, без .gitignore)", ch.Added, wantAdded)
	}
	if !reflect.DeepEqual(ch.Modified, wantModified) {
		t.Fatalf("Modified: получили %v, ожидали %v", ch.Modified, wantModified)
	}
	if !reflect.DeepEqual(ch.Deleted, wantDeleted) {
		t.Fatalf("Deleted: получили %v, ожидали %v (переименование — удаление старого пути)", ch.Deleted, wantDeleted)
	}
}

func TestWorkspaceChangesSinceRejectsIsolatedSnapshot(t *testing.T) {
	repo, base := initChangesRepo(t)
	ctx := context.Background()
	ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "chg", Name: "snap", BaseCommit: base, IsolatedSnapshot: true})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	defer func() { _ = ws.Cleanup(context.Background()) }()

	if _, err := ws.ChangesSince(ctx, base); err == nil {
		t.Fatalf("для снимка без git ChangesSince должен возвращать ошибку")
	}
}
