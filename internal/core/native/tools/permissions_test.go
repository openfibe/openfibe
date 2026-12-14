package tools_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// prmEnv — среда теста: запоминает запуск и не исполняет его.
type prmEnv struct {
	dir  string
	argv []string
}

func (e *prmEnv) Run(_ context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.dir, e.argv = dir, append([]string{name}, args...)
	return proc.Result{Stdout: []byte("from env\n")}, nil
}
func (e *prmEnv) Check(context.Context) error { return nil }
func (e *prmEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "test"} }

// chat-permissions: Refusal уходит модели как есть, без «the user rejected».
func TestApproveRefusal(t *testing.T) {
	root := t.TempDir()
	h := aprHuman{answer: tools.Decision{Refusal: "the permission mode Deny rejects commands"}}
	r := aprRun(t, aprSet(t, root, &h, nil), "touch made.txt; echo x")
	if !r.IsError || r.Content != "the permission mode Deny rejects commands" {
		t.Errorf("отказ режима: %+v", r)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("команда исполнилась: %v", entries)
	}
}

// chat-permissions: Decision.In исполняет согласованную команду в переданной
// среде шеллом в корне копии, на машине она не запускается.
func TestApproveInEnv(t *testing.T) {
	root := t.TempDir()
	env := &prmEnv{}
	h := aprHuman{answer: tools.Decision{Allow: true, In: env}}
	r := aprRun(t, aprSet(t, root, &h, nil), "touch made.txt; echo x")
	if r.IsError || !strings.Contains(r.Content, "from env") {
		t.Errorf("результат: %+v", r)
	}
	real, _ := filepath.EvalSymlinks(root)
	if env.dir != real || strings.Join(env.argv, "|") != "sh|-c|touch made.txt; echo x" {
		t.Errorf("запуск: %q %q", env.dir, env.argv)
	}
	if _, err := os.Stat(filepath.Join(root, "made.txt")); err == nil {
		t.Error("команда исполнилась на машине")
	}
	// Без In — как прежде, на машине.
	h = aprHuman{answer: tools.Decision{Allow: true}}
	if r := aprRun(t, aprSet(t, root, &h, nil), "touch made.txt; echo x"); r.IsError {
		t.Fatalf("на машине: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "made.txt")); err != nil {
		t.Errorf("без In команда не исполнилась: %v", err)
	}
}
