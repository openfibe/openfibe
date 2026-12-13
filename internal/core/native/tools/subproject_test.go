package tools

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// swarm-subprojects: команды набора подпроекта в его каталоге.

// spSet — набор инструментов name подпроекта dir в рабочей копии root.
func spSet(t *testing.T, name, dir, root string, opts Options) *Set {
	t.Helper()
	tc, _ := toolchain.Builtin(name)
	tc.Dir = dir
	opts.Root, opts.Mode, opts.Toolchain = root, executor.ModeImplement, &tc
	s, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// spPwdBin кладёт в PATH программы names, печатающие рабочий каталог.
func spPwdBin(t *testing.T, names ...string) {
	t.Helper()
	bin := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\necho cwd=$(pwd -P)\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func spRoot(t *testing.T, dirs ...string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// Спека native-executor «Тесты фронтенда у кандидата» и «Прочие команды в корне».
func TestTerminalSubprojectDir(t *testing.T) {
	spPwdBin(t, "npm")
	root := spRoot(t, "frontend/src")
	s := spSet(t, "node", "frontend", root, Options{})
	if r := tctRun(s, "npm test -- src"); r.IsError || !strings.Contains(r.Content, "cwd="+filepath.Join(root, "frontend")+"\n") {
		t.Fatalf("npm test: %+v", r)
	}
	// Путь аргумента — от каталога подпроекта: frontend/link ведёт наружу.
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "frontend", "link")); err != nil {
		t.Fatal(err)
	}
	if r := tctRun(s, "npm test -- link/x"); !r.IsError || !strings.Contains(r.Content, "outside the working copy") {
		t.Fatalf("path through the project link: %+v", r)
	}
	if r := tctRun(s, "ls frontend"); r.IsError || !strings.Contains(r.Content, "src") {
		t.Fatalf("ls in the root: %+v", r)
	}
}

// Спека native-executor «Путь из подпроекта наружу»: go подпроекта.
func TestTerminalSubprojectOutside(t *testing.T) {
	spPwdBin(t, "gofmt", "go")
	root := spRoot(t, "svc/api")
	s := spSet(t, "go", "svc/api", root, Options{})
	if r := tctRun(s, "gofmt -l /etc"); !r.IsError || !strings.Contains(r.Content, "outside the working copy") {
		t.Fatalf("gofmt -l /etc: %+v", r)
	}
	// «..» запрещён; подсказка — путь от каталога подпроекта.
	if r := tctRun(s, "go test ../../x"); !r.IsError || !strings.Contains(r.Content, "inside the project directory svc/api/") {
		t.Fatalf("go test ../../x: %+v", r)
	}
	if r := tctRun(s, "go test ./..."); r.IsError || !strings.Contains(r.Content, "cwd="+filepath.Join(root, "svc", "api")+"\n") {
		t.Fatalf("go test: %+v", r)
	}
}

// Спека native-executor «Описание терминала подпроекта».
func TestTerminalSubprojectDescription(t *testing.T) {
	for _, name := range []string{"go", "node"} {
		s := spSet(t, name, "svc/api", spRoot(t, "svc/api"), Options{})
		var desc string
		for _, sp := range s.Specs() {
			if sp.Name == "terminal" {
				desc = sp.Description
			}
		}
		if !strings.Contains(desc, "run in the project directory svc/api/") {
			t.Fatalf("%s: terminal description %q", name, desc)
		}
	}
}

// В песочнице команда набора подпроекта уходит обёрткой sh с каталогом
// позиционным аргументом, корень контейнера — корень копии.
func TestTerminalSubprojectSandbox(t *testing.T) {
	env := &tsbxEnv{}
	root := spRoot(t, "frontend")
	s := spSet(t, "node", "frontend", root, Options{Sandbox: env})
	if r := tctRun(s, "npm test"); r.IsError {
		t.Fatalf("npm test: %+v", r)
	}
	if len(env.calls) != 1 {
		t.Fatalf("calls: %+v", env.calls)
	}
	c := env.calls[0]
	if c.name != "sh" || len(c.args) < 5 || c.args[0] != "-c" || !slices.Equal(c.args[2:], []string{"sh", "frontend", "npm", "test"}) {
		t.Fatalf("sandbox call: %+v", c)
	}
	if real, _ := filepath.EvalSymlinks(c.dir); real != root {
		t.Fatalf("sandbox dir %q, want %q", c.dir, root)
	}
}
