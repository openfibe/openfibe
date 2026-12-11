package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox: terminal встроенного исполнителя в режиме песочницы (design §7).

type tsbxCall struct {
	dir  string
	name string
	args []string
}

type tsbxEnv struct {
	mu    sync.Mutex
	calls []tsbxCall
}

func (e *tsbxEnv) Run(_ context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	e.calls = append(e.calls, tsbxCall{dir: dir, name: name, args: slices.Clone(args)})
	e.mu.Unlock()
	return proc.Result{Stdout: []byte("из контейнера\n")}, nil
}

func (e *tsbxEnv) Check(context.Context) error { return nil }

func (e *tsbxEnv) Info() sandbox.Info { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func tsbxSet(t *testing.T, env sandbox.Env) (*Set, string) {
	t.Helper()
	root := t.TempDir()
	s, err := New(Options{Root: root, Mode: executor.ModeImplement, Sandbox: env})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, real
}

func tsbxTerminal(t *testing.T, s *Set, cmd string) Result {
	t.Helper()
	data, err := json.Marshal(map[string]any{"command": cmd})
	if err != nil {
		t.Fatal(err)
	}
	return s.Exec(context.Background(), "terminal", data)
}

func TestTerminalSandboxRunsInEnv(t *testing.T) {
	env := &tsbxEnv{}
	s, root := tsbxSet(t, env)
	r := tsbxTerminal(t, s, "go test ./...")
	if r.IsError {
		t.Fatalf("ошибка инструмента: %s", r.Content)
	}
	if !strings.Contains(r.Content, "exit=0") || !strings.Contains(r.Content, "из контейнера") {
		t.Fatalf("вывод команды из среды не дошёл до агента: %q", r.Content)
	}
	if len(env.calls) != 1 {
		t.Fatalf("ожидался один вызов среды, получено %d", len(env.calls))
	}
	c := env.calls[0]
	gotDir, err := filepath.EvalSymlinks(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	if gotDir != root || c.name != "go" || !slices.Equal(c.args, []string{"test", "./..."}) {
		t.Fatalf("команда среды: %+v (корень %s)", c, root)
	}
}

func TestTerminalSandboxReadsInEnv(t *testing.T) {
	env := &tsbxEnv{}
	s, _ := tsbxSet(t, env)
	r := tsbxTerminal(t, s, "cat notes.txt")
	if len(env.calls) != 1 || env.calls[0].name != "cat" {
		t.Fatalf("cat должен исполняться в среде: %+v, ответ %q", env.calls, r.Content)
	}
	if !strings.Contains(r.Content, "из контейнера") {
		t.Fatalf("ответ не из среды: %q", r.Content)
	}
	// Путь вне рабочей копии отклоняется до запуска контейнера (check-terminal-paths).
	r = tsbxTerminal(t, s, "cat /etc/hosts")
	if !r.IsError || !strings.Contains(r.Content, "outside the working copy") {
		t.Fatalf("ожидали отказ «вне рабочей копии», получили %+v", r)
	}
	if len(env.calls) != 1 {
		t.Fatalf("при отказе среда не должна вызываться: %+v", env.calls)
	}
}

func TestTerminalSandboxGitStaysOnHost(t *testing.T) {
	env := &tsbxEnv{}
	s, _ := tsbxSet(t, env)
	r := tsbxTerminal(t, s, "git status")
	if len(env.calls) != 0 {
		t.Fatalf("git не должен уходить в среду: %+v", env.calls)
	}
	if strings.Contains(r.Content, "из контейнера") {
		t.Fatalf("ответ git пришёл из среды: %q", r.Content)
	}
}

func TestTerminalSandboxRejectedCommandNotRun(t *testing.T) {
	env := &tsbxEnv{}
	s, _ := tsbxSet(t, env)
	for _, cmd := range []string{"curl example.com", "go test ./... && cat /etc/hosts", "find . -exec sh {} ;"} {
		r := tsbxTerminal(t, s, cmd)
		if !r.IsError {
			t.Errorf("%q: ожидалась ошибка инструмента, получено %q", cmd, r.Content)
		}
	}
	if len(env.calls) != 0 {
		t.Fatalf("запрещённые команды не должны доходить до среды: %+v", env.calls)
	}
}

func TestTerminalWithoutSandboxUnchanged(t *testing.T) {
	s, _ := tsbxSet(t, nil)
	r := tsbxTerminal(t, s, "ls")
	if r.IsError || !strings.Contains(r.Content, "exit=0") {
		t.Fatalf("terminal без песочницы: %+v", r)
	}
}
