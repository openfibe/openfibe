package tools_test

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

func p06Term(t *testing.T, s *tools.Set, cmd string) tools.Result {
	t.Helper()
	data, _ := json.Marshal(map[string]any{"command": cmd})
	return s.Exec(context.Background(), "terminal", data)
}

func p06Set(t *testing.T) *tools.Set {
	t.Helper()
	root := t.TempDir()
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	s, err := tools.New(tools.Options{Root: root, Mode: executor.ModeImplement})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Зонд: --ext-diff и --textconv (в т.ч. с «=» и в любой подкоманде) отклоняются без песочницы.
func TestProbe06RejectsExtDiffAndTextconv(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	s := p06Set(t)
	for _, c := range []string{
		"git diff --ext-diff", "git diff --textconv", "git diff --ext-diff=x", "git diff --textconv=x",
		"git log -p --ext-diff", "git show --textconv HEAD", "git diff --stat --ext-diff -- a.go",
		"git diff --no-ext-diff --ext-diff", "git diff --ext-diffx",
	} {
		if r := p06Term(t, s, c); !r.IsError {
			t.Errorf("%q не отклонена: %+v", c, r)
		}
	}
}

// Зонд: --no-ext-diff, --no-textconv и --text не отклоняются (сверяется начало слова).
func TestProbe06AllowsNegatedFlags(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	s := p06Set(t)
	for _, c := range []string{"git diff --no-ext-diff", "git diff --no-textconv", "git diff --text", "git diff --no-ext-diff --no-textconv --text"} {
		r := p06Term(t, s, c)
		if r.IsError || !strings.HasPrefix(r.Content, "exit=") {
			t.Errorf("%q отклонена: %+v", c, r)
		}
	}
}
