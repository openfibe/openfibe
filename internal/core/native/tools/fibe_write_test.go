package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// add-gui 3.0: запись в .fibe диалогом — только с согласия (spec chat-sessions
// «Запись в каталог .fibe только с согласия»).

func fwExec(t *testing.T, s *tools.Set, name string, in map[string]any) tools.Result {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return s.Exec(context.Background(), name, raw)
}

func TestFibeWriteForbidden(t *testing.T) {
	for _, c := range []struct {
		name, path string
		setup      func(t *testing.T, root string)
	}{
		{name: "прямо", path: ".fibe/profiles.yaml"},
		{name: "регистр", path: ".FiBe/profiles.yaml"},
		{name: "лигатура", path: ".\uFB01be/profiles.yaml"},
		{name: "невидимый знак", path: ".fi\u200Cbe/profiles.yaml"},
		{name: "вложенный", path: ".fibe/runs/x/report.json"},
		{name: "сам каталог", path: ".fibe"},
		{name: "абсолютный", path: ""},
		{name: "через ссылку", path: "cfg/profiles.yaml", setup: func(t *testing.T, root string) {
			if err := os.Mkdir(filepath.Join(root, ".fibe"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(".fibe", filepath.Join(root, "cfg")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			if c.setup != nil {
				c.setup(t, root)
			}
			path := c.path
			if path == "" {
				path = filepath.Join(root, ".fibe", "profiles.yaml")
			}
			h := &aprHuman{answer: tools.Decision{Allow: true}}
			s := aprSet(t, root, h, nil)
			res := fwExec(t, s, "write_file", map[string]any{"path": path, "content": "default_local: x\n"})
			if !res.IsError || !strings.Contains(res.Content, "writing to .fibe is forbidden in a chat") {
				t.Fatalf("запись: %+v", res)
			}
			if len(h.asked) != 0 {
				t.Fatalf("вопросы: %+v", h.asked)
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if e.Name() != ".fibe" && e.Name() != "cfg" {
					t.Fatalf("создано %q", e.Name())
				}
			}
			if _, err := os.Stat(filepath.Join(root, ".fibe", "profiles.yaml")); err == nil {
				t.Fatal("файл записан")
			}
		})
	}
}

func TestFibeEditForbidden(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	aprWrite(t, filepath.Join(root, ".fibe", "profiles.yaml"), "a: 1\n")
	// Другое имя существующего каталога — только там, где ФС считает его тем же.
	alias := ".fibe"
	if _, err := os.Stat(filepath.Join(root, ".FIBE")); err == nil {
		alias = ".FIBE"
	}
	s := aprSet(t, root, &aprHuman{answer: tools.Decision{Allow: true}}, nil)
	for _, p := range []string{".fibe/profiles.yaml", alias + "/profiles.yaml"} {
		res := fwExec(t, s, "edit_file", map[string]any{"path": p, "old_string": "1", "new_string": "2"})
		if !res.IsError || !strings.Contains(res.Content, "forbidden") {
			t.Fatalf("%s: %+v", p, res)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(root, ".fibe", "profiles.yaml")); string(data) != "a: 1\n" {
		t.Fatalf("файл изменён: %q", data)
	}
}

// Команда белого списка, которая пишет по своему пути (go, gofmt), в .fibe
// сама не идёт: она становится вопросом человеку с её полным текстом.
func TestFibeTerminalForbidden(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	aprWrite(t, filepath.Join(root, ".fibe", "x.go"), "package x\n")
	h := &aprHuman{}
	s := aprSet(t, root, h, nil)
	for _, cmd := range []string{"gofmt -w .fibe/x.go", "go build -o .fibe/profiles.yaml ./...", "go build -o=.FIBE/profiles.yaml ./..."} {
		res := aprRun(t, s, cmd)
		if !res.IsError || !strings.Contains(res.Content, "rejected") {
			t.Fatalf("%s: %+v", cmd, res)
		}
		if n := len(h.asked); n == 0 || h.asked[n-1].Command != cmd {
			t.Fatalf("%s: вопросы %+v", cmd, h.asked)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".fibe", "profiles.yaml")); err == nil {
		t.Fatal("файл записан")
	}
	// Без человека (кандидат) — как прежде.
	res := aprRun(t, aprSet(t, root, nil, nil), "gofmt -w .fibe/x.go")
	if res.IsError {
		t.Fatalf("кандидат: %+v", res)
	}
	// Чтение .fibe не запрещено.
	if res := aprRun(t, s, "cat .fibe/x.go"); res.IsError {
		t.Fatalf("чтение: %+v", res)
	}
}

// Без человека (кандидат роя) и вне .fibe — как прежде.
func TestFibeWriteOutsideDialog(t *testing.T) {
	root := t.TempDir()
	s := aprSet(t, root, nil, nil)
	if res := fwExec(t, s, "write_file", map[string]any{"path": ".fibe/profiles.yaml", "content": "a: 1\n"}); res.IsError {
		t.Fatalf("кандидат: %+v", res)
	}
	s = aprSet(t, root, &aprHuman{}, nil)
	for _, p := range []string{"fibe/x", ".fibex/x", "x/.fibe/y", ".fib/x"} {
		if res := fwExec(t, s, "write_file", map[string]any{"path": p, "content": "1"}); res.IsError {
			t.Fatalf("%s: %+v", p, res)
		}
	}
}
