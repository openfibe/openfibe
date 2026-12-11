package tools

import (
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Ревью 47beb35 (N3): edit_file без new_string не удаляет фрагмент молча.
func TestEditWithoutNewString(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.go", "package f\n\nconst A = 1\n")
	s := newSet(t, root, executor.ModeImplement)
	wantErr(t, call(t, s, "edit_file", map[string]any{"path": "f.go", "old_string": "const A = 1"}), "new_string")
	if got := read(t, filepath.Join(root, "f.go")); got != "package f\n\nconst A = 1\n" {
		t.Fatalf("f.go изменён: %q", got)
	}
	// Пустая строка — явное удаление, оно разрешено.
	wantOK(t, call(t, s, "edit_file", map[string]any{"path": "f.go", "old_string": "const A = 1\n", "new_string": ""}))
}

// Ревью 47beb35 (N5): edit_file не трогает файлы секретов.
func TestEditSecretRefused(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".env", "TOKEN=abc\n")
	s := newSet(t, root, executor.ModeImplement)
	wantErr(t, call(t, s, "edit_file", map[string]any{"path": ".env", "old_string": "TOKEN", "new_string": "X"}), "is a secret")
	if got := read(t, filepath.Join(root, ".env")); got != "TOKEN=abc\n" {
		t.Fatalf(".env изменён: %q", got)
	}
}
