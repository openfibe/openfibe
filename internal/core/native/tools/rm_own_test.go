package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// candidate-guardrails: rm в terminal удаляет только файлы, созданные через write_file.

func rmoWrite(t *testing.T, s *Set, rel string) {
	t.Helper()
	if r := call(t, s, "write_file", map[string]any{"path": rel, "content": "package x\n"}); r.IsError {
		t.Fatalf("write_file %s: %+v", rel, r)
	}
}

func rmoRun(t *testing.T, s *Set, cmd string) Result {
	t.Helper()
	return call(t, s, "terminal", map[string]any{"command": cmd})
}

func rmoExists(p string) bool { _, err := os.Lstat(p); return err == nil }

func rmoOK(t *testing.T, s *Set, cmd string) {
	t.Helper()
	if r := rmoRun(t, s, cmd); r.IsError || !strings.HasPrefix(r.Content, "exit=0") {
		t.Fatalf("%s: ожидали exit=0 без ошибки, получили %+v", cmd, r)
	}
}

func TestRmOwnFile(t *testing.T) {
	root := t.TempDir()
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{"rm scratch.go", "rm -f scratch.go", "rm -- scratch.go", "rm ./scratch.go", "rm " + filepath.Join(root, "scratch.go"), "rm --force scratch.go", "rm -ff scratch.go", "rm scratch.go scratch.go", "rm scratch.go ./scratch.go"} {
		rmoWrite(t, s, "scratch.go") // созданный заново файл снова свой
		rmoOK(t, s, cmd)
		if rmoExists(filepath.Join(root, "scratch.go")) {
			t.Fatalf("%s: файл остался", cmd)
		}
	}
	rmoWrite(t, s, "a.go")
	rmoWrite(t, s, "b.go")
	rmoOK(t, s, "rm a.go b.go")
	if rmoExists(filepath.Join(root, "a.go")) || rmoExists(filepath.Join(root, "b.go")) {
		t.Fatal("rm a.go b.go: файлы остались")
	}
	// Файл, который агент создал и потом поправил, остаётся своим.
	rmoWrite(t, s, "c.go")
	rmoWrite(t, s, "c.go")
	if r := call(t, s, "edit_file", map[string]any{"path": "c.go", "old_string": "x", "new_string": "y"}); r.IsError {
		t.Fatal(r.Content)
	}
	rmoOK(t, s, "rm c.go")
	// Режим test_only — тоже с записью.
	ts := newSet(t, root, executor.ModeTestOnly)
	rmoWrite(t, ts, "d_test.go")
	rmoOK(t, ts, "rm d_test.go")
}

func TestRmOwnDir(t *testing.T) {
	root := t.TempDir()
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{"rm -rf tmpdebug", "rm -r tmpdebug/", "rm -fr tmpdebug", "rm -R tmpdebug", "rm -r -f tmpdebug", "rm --recursive tmpdebug", "rm -Rfr tmpdebug", "rm -rf tmpdebug tmpdebug/sub"} {
		rmoWrite(t, s, "tmpdebug/main.go")
		rmoWrite(t, s, "tmpdebug/sub/a.go")
		if r := rmoRun(t, s, "rm tmpdebug"); !r.IsError || !rmoExists(filepath.Join(root, "tmpdebug/main.go")) {
			t.Fatalf("каталог без -r: ожидали отказ, получили %+v", r)
		}
		rmoOK(t, s, cmd)
		if rmoExists(filepath.Join(root, "tmpdebug")) {
			t.Fatalf("%s: каталог остался", cmd)
		}
	}
	// Опустевший каталог тоже убирается.
	rmoWrite(t, s, "tmpdebug/main.go")
	rmoOK(t, s, "rm tmpdebug/main.go")
	rmoOK(t, s, "rm -r tmpdebug")
	if rmoExists(filepath.Join(root, "tmpdebug")) {
		t.Fatal("пустой каталог остался")
	}
	// Файл и его каталог в одной команде.
	rmoWrite(t, s, "tmpdebug/main.go")
	rmoOK(t, s, "rm -r tmpdebug/main.go tmpdebug")
	if rmoExists(filepath.Join(root, "tmpdebug")) {
		t.Fatal("каталог остался")
	}
}

func TestRmRefusesForeign(t *testing.T) {
	root := t.TempDir()
	put(t, root, "a.go", "package a\n")
	put(t, root, "pkg/b.go", "package b\n")
	s := newSet(t, root, executor.ModeImplement)
	rmoWrite(t, s, "a.go") // перезапись не делает файл своим
	rmoWrite(t, s, "pkg/own.go")
	rmoWrite(t, s, "own.go")
	for _, cmd := range []string{
		"rm a.go", "rm -f a.go", "rm -rf pkg", "rm -rf pkg/b.go", "rm own.go a.go", "rm a.go own.go",
		"rm -rf pkg/own.go pkg", "rm -rf .", "rm -rf ./", "rm nope.go", "rm -f nope.go", "rm own.go nope.go",
		"rm -i own.go", "rm -rfv own.go", "rm --no-preserve-root own.go", "rm -", "rm", "rm -f", "rm -rf --",
	} {
		r := rmoRun(t, s, cmd)
		wantErr(t, r, "command not allowed")
		for _, f := range []string{"a.go", "pkg/b.go", "pkg/own.go", "own.go"} {
			if !rmoExists(filepath.Join(root, f)) {
				t.Fatalf("%s: удалён %s", cmd, f)
			}
		}
	}
	// В копии, где всё своё, корень всё равно не удаляется.
	clean := t.TempDir()
	cs := newSet(t, clean, executor.ModeImplement)
	rmoWrite(t, cs, "own.go")
	wantErr(t, rmoRun(t, cs, "rm -rf ."), "command not allowed")
	if !rmoExists(filepath.Join(clean, "own.go")) {
		t.Fatal("rm -rf . опустошил копию")
	}
}

func TestRmSymlinks(t *testing.T) {
	outside := t.TempDir()
	put(t, outside, "keep.txt", "keep")
	root := t.TempDir()
	put(t, root, "victim.go", "package v\n")
	s := newSet(t, root, executor.ModeImplement)
	// Свой файл подменён ссылкой.
	rmoWrite(t, s, "own.go")
	if err := os.Remove(filepath.Join(root, "own.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("victim.go", filepath.Join(root, "own.go")); err != nil {
		t.Fatal(err)
	}
	if r := rmoRun(t, s, "rm -rf own.go"); !r.IsError {
		t.Fatalf("ссылка вместо файла: %+v", r)
	}
	// В своём каталоге — ссылка наружу.
	rmoWrite(t, s, "tmp/main.go")
	if err := os.Symlink(outside, filepath.Join(root, "tmp", "ext")); err != nil {
		t.Fatal(err)
	}
	if r := rmoRun(t, s, "rm -rf tmp"); !r.IsError {
		t.Fatalf("ссылка в каталоге: %+v", r)
	}
	if !rmoExists(filepath.Join(outside, "keep.txt")) || !rmoExists(filepath.Join(root, "victim.go")) || !rmoExists(filepath.Join(root, "tmp/main.go")) {
		t.Fatal("удалено чужое")
	}
	// Вне копии и через «..».
	for _, cmd := range []string{"rm " + filepath.Join(outside, "keep.txt"), "rm -rf " + outside, "rm tmp/../own.go"} {
		if r := rmoRun(t, s, cmd); !r.IsError {
			t.Fatalf("%s: ожидали отказ, получили %+v", cmd, r)
		}
	}
	if !rmoExists(filepath.Join(outside, "keep.txt")) {
		t.Fatal("удалён файл вне копии")
	}
}

func TestRmModesAndAllowlist(t *testing.T) {
	root := t.TempDir()
	put(t, root, "own.go", "package x\n")
	wantErr(t, rmoRun(t, newSet(t, root, executor.ModeReadOnly), "rm own.go"), "command not allowed")
	s, err := New(Options{Root: root, Mode: executor.ModeImplement, Allow: []string{"ls"}})
	if err != nil {
		t.Fatal(err)
	}
	rmoWrite(t, s, "mine.go")
	wantErr(t, rmoRun(t, s, "rm mine.go"), "command not allowed")
	if !rmoExists(filepath.Join(root, "mine.go")) || !rmoExists(filepath.Join(root, "own.go")) {
		t.Fatal("файл удалён")
	}
}

func TestRmSandboxStaysOnHost(t *testing.T) {
	env := &tsbxEnv{}
	s, root := tsbxSet(t, env)
	rmoWrite(t, s, "scratch.go")
	rmoOK(t, s, "rm scratch.go")
	if rmoExists(filepath.Join(root, "scratch.go")) {
		t.Fatal("файл остался")
	}
	if len(env.calls) != 0 {
		t.Fatalf("rm не должен уходить в песочницу: %+v", env.calls)
	}
}

func TestTerminalDescriptionNamesRm(t *testing.T) {
	for _, spec := range newSet(t, t.TempDir(), executor.ModeImplement).Specs() {
		if spec.Name == "terminal" {
			if !strings.Contains(spec.Description, "`rm`") || !strings.Contains(spec.Description, "files you created with write_file") {
				t.Fatalf("описание не называет rm: %s", spec.Description)
			}
			return
		}
	}
	t.Fatal("нет инструмента terminal")
}
