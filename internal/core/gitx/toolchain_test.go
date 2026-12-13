package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// swarm-any-language: правило тестового файла набора и зависимости в копиях.

func TestDiffUsesToolchainTests(t *testing.T) {
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"src/sum.ts": "a\n", "src/sum.test.ts": "t\n"})
	ctx := context.Background()
	repo := NewRepo(dir)
	repo.IsTest = func(p string) bool { return strings.Contains(p, ".test.") }
	base := ocGit(t, dir, "rev-parse", "HEAD")
	ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "tc", Name: "c1", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	ocWrite(t, filepath.Join(ws.Path, "src/sum.ts"), "b\n", 0o644)
	ocWrite(t, filepath.Join(ws.Path, "src/sum.test.ts"), "u\nv\n", 0o644)
	diff, err := ws.Diff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if diff.DiffLines != 2 || !slices.Equal(diff.SourceFiles, []string{"src/sum.ts"}) {
		t.Fatalf("DiffLines = %d, SourceFiles = %q", diff.DiffLines, diff.SourceFiles)
	}
}

func TestCreateWorkspaceWithDeps(t *testing.T) {
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"a.txt": "a\n"})
	ctx := context.Background()
	repo := NewRepo(dir)
	var got []string
	repo.PrepareDeps = func(_ context.Context, d string) error {
		got = append(got, filepath.Base(d))
		return nil
	}
	base := ocGit(t, dir, "rev-parse", "HEAD")
	if _, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "d", Name: "plain", BaseCommit: base}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "d", Name: "deps", BaseCommit: base, WithDeps: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"d-deps"}) {
		t.Fatalf("PrepareDeps called for %q", got)
	}
	// Сбой подготовки — ошибка и убранная копия.
	repo.PrepareDeps = func(context.Context, string) error { return errors.New("boom") }
	_, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "d", Name: "bad", BaseCommit: base, WithDeps: true})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if _, sErr := os.Stat(filepath.Join(dir, ".fibe", "wt", "d-bad")); !errors.Is(sErr, os.ErrNotExist) {
		t.Fatalf("working copy left: %v", sErr)
	}
}
