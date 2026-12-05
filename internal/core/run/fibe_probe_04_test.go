package run

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Зонд: непустой каталог на месте файла остаётся нетронутым (os.Remove, не RemoveAll);
// ошибка записи возвращается как есть, с путём, не присоединённая к ошибке удаления.
func TestProbeWriteOrRemoveKeepsNonEmptyDir(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "c1.patch")
	inner := filepath.Join(p, "inner.txt")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inner, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := writeOrRemove(p, []byte("x"))
	if err == nil {
		t.Fatal("ожидали ошибку записи")
	}
	if !strings.Contains(err.Error(), p) {
		t.Fatalf("в ошибке должен быть путь %s: %v", p, err)
	}
	var pe *fs.PathError
	if !errors.As(err, &pe) || pe.Op != "open" {
		t.Fatalf("ожидали PathError записи (open), получили %#v", err)
	}
	if _, ok := err.(interface{ Unwrap() []error }); ok {
		t.Fatalf("ошибка не должна быть объединением: %v", err)
	}
	if b, rerr := os.ReadFile(inner); rerr != nil || string(b) != "keep" {
		t.Fatalf("содержимое каталога тронуто: %q %v", b, rerr)
	}
}

// Зонд: при сбое записи (нет родительского каталога) возвращается ошибка и ничего не создаётся.
func TestProbeWriteOrRemoveMissingParent(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "нет", "c1.patch")
	if err := writeOrRemove(p, []byte("x")); err == nil {
		t.Fatal("ожидали ошибку")
	}
	if _, err := os.Lstat(filepath.Join(root, "нет")); !os.IsNotExist(err) {
		t.Fatalf("каталог не должен создаваться: %v", err)
	}
}
