package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fix-agent-files: файлы агентов читаются из индекса рабочей копии.
func TestWorkspaceReadStaged(t *testing.T) {
	repo, base := initChangesRepo(t)
	ctx := context.Background()
	ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "rs", Name: "w", BaseCommit: base})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	defer func() { _ = ws.Cleanup(context.Background()) }()

	secret := filepath.Join(t.TempDir(), "secret")
	writeTestFile(t, secret, "HOST-SECRET\n")
	writeTestFile(t, filepath.Join(ws.Path, "x_test.go"), "package a\n// проиндексировано\n")
	writeTestFile(t, filepath.Join(ws.Path, "a*b_test.go"), "звёздочка\n")
	writeTestFile(t, filepath.Join(ws.Path, "ab_test.go"), "без звёздочки\n")
	if err := os.Symlink(secret, filepath.Join(ws.Path, "link_test.go")); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.ChangesSince(ctx, base); err != nil {
		t.Fatalf("ChangesSince: %v", err)
	}

	// Подмена на диске после индексации не влияет на чтение.
	if err := os.Remove(filepath.Join(ws.Path, "x_test.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(ws.Path, "x_test.go")); err != nil {
		t.Fatal(err)
	}
	data, err := ws.ReadStaged(ctx, "x_test.go")
	if err != nil || string(data) != "package a\n// проиндексировано\n" {
		t.Fatalf("ReadStaged должен вернуть проиндексированное содержимое: %q %v", data, err)
	}

	if _, err := ws.ReadStaged(ctx, "link_test.go"); !errors.Is(err, ErrNotRegularFile) {
		t.Fatalf("ссылка в индексе — ErrNotRegularFile, получили %v", err)
	}
	if _, err := ws.ReadStaged(ctx, "нет_такого_test.go"); !errors.Is(err, ErrNotRegularFile) {
		t.Fatalf("путь не в индексе — ErrNotRegularFile, получили %v", err)
	}
	if data, err := ws.ReadStaged(ctx, "a*b_test.go"); err != nil || string(data) != "звёздочка\n" {
		t.Fatalf("путь с * читается буквально: %q %v", data, err)
	}
}
