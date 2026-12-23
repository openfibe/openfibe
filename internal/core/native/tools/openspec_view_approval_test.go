package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// openspecViewEnv — поддельный openspec в PATH: записывает полученные аргументы
// по одному в лог и печатает маркер. Прямой запуск и запуск через оболочку
// различаются только тем, что оболочке сначала нужен запрос человеку.
type openspecViewEnv struct {
	root string
	bin  string
	log  string
}

func openspecViewSetup(t *testing.T) openspecViewEnv {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "openspec-argv.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$OPENSPEC_VIEW_LOG\"\nprintf 'openspec-output\\n'\n"
	if err := os.WriteFile(filepath.Join(bin, "openspec"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OPENSPEC_VIEW_LOG", log)
	return openspecViewEnv{root: root, bin: bin, log: log}
}

func (e openspecViewEnv) argv(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(e.log)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	text := strings.TrimRight(string(data), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func openspecViewSet(t *testing.T, env openspecViewEnv, h *aprHuman, change func(*tools.Options)) *tools.Set {
	t.Helper()
	opts := tools.Options{Root: env.root, Mode: executor.ModeImplement}
	if h != nil {
		opts.Approve = h.approve
	}
	if change != nil {
		change(&opts)
	}
	s, err := tools.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func openspecViewRun(t *testing.T, s *tools.Set, cmd string) tools.Result {
	t.Helper()
	in, err := json.Marshal(map[string]string{"command": cmd})
	if err != nil {
		t.Fatal(err)
	}
	return s.Exec(context.Background(), "terminal", in)
}

func TestOpenspecViewExactFormsRunDirectlyWithoutApproval(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		want []string
	}{
		{"openspec list --json", []string{"list", "--json"}},
		{"openspec context --json", []string{"context", "--json"}},
	} {
		t.Run(tc.cmd, func(t *testing.T) {
			env := openspecViewSetup(t)
			h := &aprHuman{answer: tools.Decision{Allow: false}}
			var changes sync.Mutex
			changeCalls := 0
			s := openspecViewSet(t, env, h, func(o *tools.Options) {
				o.Change = func(_ context.Context, _ string, do func() tools.Result) tools.Result {
					changes.Lock()
					changeCalls++
					changes.Unlock()
					return do()
				}
			})
			r := openspecViewRun(t, s, tc.cmd)
			if r.IsError || !strings.Contains(r.Content, "openspec-output") {
				t.Fatalf("result: %+v", r)
			}
			if len(h.asked) != 0 {
				t.Fatalf("approval asked for exact form: %+v", h.asked)
			}
			if got := env.argv(t); len(got) != len(tc.want) || strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Fatalf("argv: got %+v want %+v", got, tc.want)
			}
			changes.Lock()
			defer changes.Unlock()
			if changeCalls != 0 {
				t.Fatalf("read-only openspec went through Change: %+v", changeCalls)
			}
			if !tools.IsReadOnlyCommand(tc.cmd) {
				t.Fatalf("IsReadOnlyCommand should accept %+v", tc.cmd)
			}
		})
	}
}

func TestOpenspecViewExactFormsInReadOnlyMode(t *testing.T) {
	for _, cmd := range []string{"openspec list --json", "openspec context --json"} {
		env := openspecViewSetup(t)
		h := &aprHuman{answer: tools.Decision{Allow: false}}
		s := openspecViewSet(t, env, h, func(o *tools.Options) { o.Mode = executor.ModeReadOnly })
		r := openspecViewRun(t, s, cmd)
		if !r.IsError {
			t.Fatalf("readonly result for %+v: %+v", cmd, r)
		}
		if len(h.asked) != 0 {
			t.Fatalf("readonly approval asked for %+v: %+v", cmd, h.asked)
		}
	}
}

func TestOpenspecViewForbiddenFormsKeepPreviousPolicy(t *testing.T) {
	for _, cmd := range []string{
		"openspec list --json --store x",
		"openspec context --json --store x",
		"openspec list",
		"openspec context",
		"openspec list --json extra",
		"openspec context --json extra",
		"openspec list --yaml",
		"openspec --json list",
		"openspec show --json",
		"openspec archive --json",
		"openspec archive",
		"openspec list --json; echo hi",
		"openspec list --json && echo hi",
		"openspec context --json | cat",
		"openspec list --json > out.txt",
		"openspec list --json $HOME",
		"openspec list --json .env",
	} {
		t.Run(cmd, func(t *testing.T) {
			env := openspecViewSetup(t)
			h := &aprHuman{answer: tools.Decision{Allow: true}}
			s := openspecViewSet(t, env, h, nil)
			r := openspecViewRun(t, s, cmd)
			if len(h.asked) != 1 || h.asked[0].Command != cmd {
				t.Fatalf("approval for %+v: got %+v result %+v", cmd, h.asked, r)
			}
			if tools.IsReadOnlyCommand(cmd) {
				t.Fatalf("IsReadOnlyCommand should reject %+v", cmd)
			}
		})
	}
}

func TestOpenspecViewForbiddenFormDeniedDoesNotRun(t *testing.T) {
	env := openspecViewSetup(t)
	h := &aprHuman{answer: tools.Decision{Allow: false, Comment: "no"}}
	s := openspecViewSet(t, env, h, nil)
	r := openspecViewRun(t, s, "openspec archive --json")
	if !r.IsError || len(h.asked) != 1 {
		t.Fatalf("denied result: %+v asked %+v", r, h.asked)
	}
	if got := env.argv(t); len(got) != 0 {
		t.Fatalf("denied command ran: argv %+v", got)
	}
}
