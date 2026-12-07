package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

func TestProbeGlobAndGrepSkips(t *testing.T) {
	root := t.TempDir()
	s, err := tools.New(tools.Options{Root: root, Mode: executor.ModeImplement})
	if err != nil {
		t.Fatal(err)
	}
	put := func(rel, c string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	call := func(name string, in map[string]any) tools.Result {
		b, _ := json.Marshal(in)
		return s.Exec(context.Background(), name, b)
	}
	put("main.go", "package main // needle\n")
	put("a/b/c/deep.go", "package c // needle\n")
	put(".git/hidden.go", "needle\n")
	put(".env", "needle=1\n")
	put("bin.dat", "needle\x00\x01")

	r := call("glob", map[string]any{"pattern": "**/*.go"})
	if r.IsError || !strings.Contains(r.Content, "main.go") || !strings.Contains(r.Content, "a/b/c/deep.go") {
		t.Fatalf("glob **: %+v", r)
	}
	if strings.Contains(r.Content, ".git/") {
		t.Errorf(".git не должен обходиться: %s", r.Content)
	}
	r = call("glob", map[string]any{"pattern": "**/*.rs"})
	if r.IsError || !strings.Contains(r.Content, "файлов нет") {
		t.Errorf("пустой glob: %+v", r)
	}
	r = call("grep", map[string]any{"pattern": "needle"})
	if r.IsError {
		t.Fatal(r.Content)
	}
	for _, bad := range []string{".git/", ".env", "bin.dat"} {
		if strings.Contains(r.Content, bad) {
			t.Errorf("grep не должен показывать %s: %s", bad, r.Content)
		}
	}
	if !strings.Contains(r.Content, "main.go") {
		t.Errorf("grep без main.go: %s", r.Content)
	}
	r = call("grep", map[string]any{"pattern": "zzzzqq"})
	if r.IsError || !strings.Contains(r.Content, "совпадений нет") {
		t.Errorf("пустой grep: %+v", r)
	}
}
