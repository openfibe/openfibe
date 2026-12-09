package sandbox_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

func pbExists(p string) bool { _, err := os.Lstat(p); return err == nil }

// Новая запись .git, созданная командой, удаляется; прежняя остаётся; ошибка команды сохраняется.
func TestProbeCleanupNewGitKeepsOld(t *testing.T) {
	w := t.TempDir()
	old := filepath.Join(w, "old", ".git")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("команда упала")
	c, _ := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				_ = os.MkdirAll(filepath.Join(w, "evil", ".git", "hooks"), 0o755)
				_ = os.WriteFile(filepath.Join(w, ".git"), []byte("x"), 0o644)
				return proc.Result{}, sentinel
			}
			return proc.Result{}, nil
		}})
	_, err := c.Run(context.Background(), w, "true")
	if !errors.Is(err, sentinel) {
		t.Fatalf("ошибка команды потеряна: %v", err)
	}
	if !pbExists(old) {
		t.Fatal("прежняя запись удалена")
	}
	if pbExists(filepath.Join(w, "evil", ".git")) || pbExists(filepath.Join(w, ".git")) {
		t.Fatal("новая запись .git не удалена")
	}
}

// Новая символическая ссылка .git удаляется сама, цель остаётся.
func TestProbeCleanupSymlinkNotTarget(t *testing.T) {
	w := t.TempDir()
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, _ := sandbox.NewContainer(sandbox.Options{Image: "i", BuildCache: "/b",
		Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
			if len(args) > 0 && args[0] == "run" {
				_ = os.Symlink(target, filepath.Join(w, ".git"))
			}
			return proc.Result{}, nil
		}})
	if _, err := c.Run(context.Background(), w, "true"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if pbExists(filepath.Join(w, ".git")) {
		t.Fatal("ссылка не удалена")
	}
	if !pbExists(filepath.Join(target, "keep")) {
		t.Fatal("цель ссылки удалена")
	}
}
