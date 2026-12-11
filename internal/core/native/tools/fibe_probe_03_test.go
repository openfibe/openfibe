package tools_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

func probeTerm(t *testing.T, o tools.Options, cmd string) tools.Result {
	t.Helper()
	o.Root = t.TempDir()
	s, err := tools.New(o)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"command": cmd})
	return s.Exec(context.Background(), "terminal", b)
}

func TestProbeTerminalPolicy(t *testing.T) {
	impl := tools.Options{Mode: executor.ModeImplement}
	for _, c := range []string{"ls $(pwd)", "ls `pwd`", "ls > x", "ls < x", "ls & ls", "ls\nls", "ls | cat", "ls; ls"} {
		r := probeTerm(t, impl, c)
		if !r.IsError || !strings.Contains(r.Content, "command composition") {
			t.Errorf("%q: ожидали композицию: %+v", c, r)
		}
	}
	for _, c := range []string{"find . -exec ls", "find . -delete", "rg --pre=cat x", "git diff --output=x", "rm -rf x", "echo hi"} {
		if r := probeTerm(t, impl, c); !r.IsError {
			t.Errorf("%q должна быть отклонена: %+v", c, r)
		}
	}
	r := probeTerm(t, impl, "cat no-such-file")
	if r.IsError || !strings.HasPrefix(r.Content, "exit=") || strings.HasPrefix(r.Content, "exit=0") {
		t.Errorf("ненулевой код — не ошибка: %+v", r)
	}
	r = probeTerm(t, impl, "ls")
	if r.IsError || !strings.HasPrefix(r.Content, "exit=0\n") {
		t.Errorf("ls: %+v", r)
	}
}

func TestProbeTerminalReadonlyAndAllow(t *testing.T) {
	r := probeTerm(t, tools.Options{Mode: executor.ModeReadOnly}, "go version")
	if !r.IsError || !strings.Contains(r.Content, "command not allowed") {
		t.Errorf("readonly go: %+v", r)
	}
	if r := probeTerm(t, tools.Options{Mode: executor.ModeReadOnly}, "ls"); r.IsError {
		t.Errorf("readonly ls: %+v", r)
	}
	al := tools.Options{Mode: executor.ModeImplement, Allow: []string{"echo"}}
	r = probeTerm(t, al, "echo hi")
	if r.IsError || !strings.Contains(r.Content, "hi") {
		t.Errorf("Allow echo: %+v", r)
	}
	if r := probeTerm(t, al, "ls"); !r.IsError {
		t.Errorf("Allow заменяет белый список: %+v", r)
	}
}
