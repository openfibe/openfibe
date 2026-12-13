package testauthor

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// swarm-any-language: тестовые файлы, приёмка и промпт test_author по набору.

func tcaRepo(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "config", "user.name", "test")
	gitIn(t, dir, "config", "user.email", "test@local")
	for name, body := range files {
		writeFile(t, filepath.Join(dir, name), body)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-qm", "initial")
	return dir, gitIn(t, dir, "rev-parse", "HEAD")
}

func tcaRun(t *testing.T, repo, base, id, gateCmd, tcName string, write map[string]string) (Attempt, string) {
	t.Helper()
	tc, _ := toolchain.Builtin(tcName)
	var prompt string
	exe := &stubExec{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		prompt = req.Prompt
		for p, body := range write {
			writeFile(t, filepath.Join(req.WorkDir, p), body)
		}
		return executor.ExecResult{}, nil
	}}
	o := opts(repo, base, id, gateCmd)
	o.Toolchain = &tc
	a, err := Run(context.Background(), gitx.NewRepo(repo), exe, o)
	if err != nil {
		t.Fatal(err)
	}
	return a, prompt
}

// «Тест проекта на Python».
func TestPythonAttemptFiles(t *testing.T) {
	repo, base := tcaRepo(t, map[string]string{"pyproject.toml": "", "app/slug.py": "x = 1\n"})
	a, _ := tcaRun(t, repo, base, "py", "test ! -f tests/test_slug.py", "python", map[string]string{
		"tests/test_slug.py": "def test_x(:\n", // синтаксис Python не проверяется
		"app/slug.py":        "x = 2\n",
	})
	if !a.Accepted || !reflect.DeepEqual(a.Files, []string{"tests/test_slug.py"}) || !reflect.DeepEqual(a.IgnoredFiles, []string{"app/slug.py"}) {
		t.Fatalf("attempt %+v", a)
	}
}

// «Попытка в проекте не на Go» и «Промпт в проекте на Node».
func TestNodeAttemptAndPrompt(t *testing.T) {
	repo, base := tcaRepo(t, map[string]string{"package.json": "{}\n", "src/sum.ts": "x\n"})
	a, prompt := tcaRun(t, repo, base, "node", "test ! -f src/sum.test.ts", "node", map[string]string{
		"src/sum.test.ts": "this is { not parsed\n",
	})
	if !a.Accepted || !reflect.DeepEqual(a.Files, []string{"src/sum.test.ts"}) {
		t.Fatalf("attempt %+v", a)
	}
	node, _ := toolchain.Builtin("node")
	if !strings.Contains(prompt, "**/*.test.*") || !strings.Contains(prompt, node.TestHint) || strings.Contains(prompt, "_test.go") {
		t.Fatalf("prompt:\n%s", prompt)
	}
	// Нетестовый новый файл — «нет новых тестов».
	a, _ = tcaRun(t, repo, base, "node2", "false", "node", map[string]string{"src/helper.ts": "y\n"})
	if a.Accepted || a.Failure != "no new tests" {
		t.Fatalf("attempt %+v", a)
	}
}

// У go промпт прежний.
func TestGoPromptUnchanged(t *testing.T) {
	g, _ := toolchain.Builtin("go")
	if authorPromptFor("task", g) != authorPrompt("task") {
		t.Fatal("go prompt changed")
	}
}
