package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// candidate-guardrails: края rm, которые не держал первый набор тестов (мутации приёмки).

// Свой файл внутри своего каталога подменён ссылкой: каталог не удаляется.
func TestRmOwnFileReplacedByLinkInDir(t *testing.T) {
	root := t.TempDir()
	put(t, root, "victim.go", "package v\n")
	s := newSet(t, root, executor.ModeImplement)
	rmoWrite(t, s, "tmp/main.go")
	link := filepath.Join(root, "tmp", "main.go")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../victim.go", link); err != nil {
		t.Fatal(err)
	}
	wantErr(t, rmoRun(t, s, "rm -rf tmp"), "command not allowed")
	if !rmoExists(link) || !rmoExists(filepath.Join(root, "victim.go")) {
		t.Fatal("ссылка или её цель удалена")
	}
}

// Ссылка на свой файл: ни ссылка, ни цель не удаляются.
func TestRmLinkToOwnFile(t *testing.T) {
	root := t.TempDir()
	s := newSet(t, root, executor.ModeImplement)
	rmoWrite(t, s, "own.go")
	if err := os.Symlink("own.go", filepath.Join(root, "link.go")); err != nil {
		t.Fatal(err)
	}
	if r := rmoRun(t, s, "rm link.go"); !r.IsError {
		t.Fatalf("ожидали отказ, получили %+v", r)
	}
	if !rmoExists(filepath.Join(root, "own.go")) || !rmoExists(filepath.Join(root, "link.go")) {
		t.Fatal("ссылка или её цель удалена")
	}
}

// После удаления путь больше не свой: файл на его месте создал не агент.
func TestRmForgetsRemovedFile(t *testing.T) {
	root := t.TempDir()
	s := newSet(t, root, executor.ModeImplement)
	rmoWrite(t, s, "gen.go")
	rmoOK(t, s, "rm gen.go")
	put(t, root, "gen.go", "package g\n")
	wantErr(t, rmoRun(t, s, "rm gen.go"), "command not allowed")
	if !rmoExists(filepath.Join(root, "gen.go")) {
		t.Fatal("удалён чужой файл")
	}
}
