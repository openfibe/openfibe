package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// swarm-any-language: команды и окружение terminal по набору инструментов.

func tctSet(t *testing.T, name string, root string) *Set {
	t.Helper()
	tc, _ := toolchain.Builtin(name)
	s, err := New(Options{Root: root, Mode: executor.ModeImplement, Toolchain: &tc})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func tctRun(s *Set, cmd string) Result {
	in, _ := json.Marshal(map[string]string{"command": cmd})
	return s.Exec(context.Background(), "terminal", in)
}

// fakeBin кладёт в PATH программы name, печатающие своё окружение.
func tctFakeBin(t *testing.T, names ...string) {
	t.Helper()
	bin := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(bin, n), []byte("#!/bin/sh\nenv\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestTerminalNodeCommands(t *testing.T) {
	tctFakeBin(t, "npm", "cargo")
	s := tctSet(t, "node", t.TempDir())
	// «Тесты Node у кандидата».
	res := tctRun(s, "npm test -- --run")
	if res.IsError || !strings.Contains(res.Content, "npm_config_offline=true") {
		t.Fatalf("npm test: %+v", res)
	}
	// «Чужой менеджер пакетов», «Установка пакета кандидатом», go — не у node.
	for _, cmd := range []string{"cargo test", "npm install left-pad", "go test ./...", "gofmt -l ."} {
		if r := tctRun(s, cmd); !r.IsError || !strings.Contains(r.Content, "command not allowed") {
			t.Fatalf("%s: %+v", cmd, r)
		}
	}
	// Команды не из набора не получают его окружение.
	if r := tctRun(s, "ls"); r.IsError || strings.Contains(r.Content, "npm_config_offline") {
		t.Fatalf("ls: %+v", r)
	}
}

func TestTerminalPythonAndRustEnv(t *testing.T) {
	tctFakeBin(t, "python", "cargo")
	if r := tctRun(tctSet(t, "python", t.TempDir()), "python -m pytest -q"); r.IsError || !strings.Contains(r.Content, "PIP_NO_INDEX=1") {
		t.Fatalf("python: %+v", r)
	}
	if r := tctRun(tctSet(t, "python", t.TempDir()), "python -c x"); !r.IsError {
		t.Fatalf("python -c allowed: %+v", r)
	}
	if r := tctRun(tctSet(t, "rust", t.TempDir()), "cargo test"); r.IsError || !strings.Contains(r.Content, "CARGO_NET_OFFLINE=true") {
		t.Fatalf("cargo: %+v", r)
	}
}

// Описание terminal: у go прежнее, у node — команды набора без go get.
func TestTerminalDescriptionByToolchain(t *testing.T) {
	desc := func(s *Set) string {
		for _, sp := range s.Specs() {
			if sp.Name == "terminal" {
				return sp.Description
			}
		}
		return ""
	}
	g := desc(tctSet(t, "go", t.TempDir()))
	if g != descriptions["terminal"] || !strings.Contains(g, "go get") {
		t.Fatalf("go: %s", g)
	}
	n := desc(tctSet(t, "node", t.TempDir()))
	if !strings.Contains(n, "npm test") || !strings.Contains(n, "without network access") || strings.Contains(n, "go get") {
		t.Fatalf("node: %s", n)
	}
}

// Явный набор go со своими командами и env: команды разрешены, env у команд
// набора, go — как прежде; встроенный go описание не меняет.
func TestTerminalExplicitGoCommands(t *testing.T) {
	tctFakeBin(t, "make")
	tc, _ := toolchain.Builtin("go")
	tc.Commands = append(tc.Commands, "make test")
	tc.Env = []string{"FIBE_X=1"}
	s, err := New(Options{Root: t.TempDir(), Mode: executor.ModeImplement, Toolchain: &tc})
	if err != nil {
		t.Fatal(err)
	}
	if r := tctRun(s, "make test"); r.IsError || !strings.Contains(r.Content, "FIBE_X=1") {
		t.Fatalf("make test: %+v", r)
	}
	if r := tctRun(s, "make clean"); !r.IsError {
		t.Fatalf("make clean allowed: %+v", r)
	}
	if r := tctRun(s, "go version"); r.IsError {
		t.Fatalf("go version: %+v", r)
	}
	if r := tctRun(s, "go env"); r.IsError || strings.Contains(r.Content, "FIBE_X") {
		t.Fatalf("go got the toolchain env: %+v", r)
	}
	for _, sp := range s.Specs() {
		if sp.Name == "terminal" && !strings.Contains(sp.Description, "`make test`") {
			t.Fatalf("terminal description: %s", sp.Description)
		}
	}
}
