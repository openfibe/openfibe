package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// workspace-boundaries: git терминала не поднимается из рабочей копии в репозиторий пользователя.
func TestTerminalGitDoesNotClimbToUserRepo(t *testing.T) {
	user := t.TempDir()
	c := exec.Command("git", "init", "-q")
	c.Dir = user
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	put(t, user, "notes.txt", "заметки\n")
	ws := filepath.Join(user, ".fibe", "wt", "c1")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	r := call(t, newSet(t, ws, executor.ModeImplement), "terminal", map[string]any{"command": "git status"})
	if !strings.Contains(r.Content, "not a git repository") || strings.Contains(r.Content, "notes.txt") {
		t.Fatalf("git status в копии без .git: %+v", r)
	}
}

// Закоммиченный go.work в подкаталоге копии действует, а GOWORK из окружения fibe — нет.
func TestTerminalGoWorkInSubdir(t *testing.T) {
	root := t.TempDir()
	put(t, root, "backend/go.work", "go 1.22\n\nuse (\n\t./a\n\t./b\n)\n")
	put(t, root, "backend/a/go.mod", "module example.com/a\n\ngo 1.22\n")
	put(t, root, "backend/a/a.go", "package a\n\nconst A = 1\n")
	put(t, root, "backend/b/go.mod", "module example.com/b\n\ngo 1.22\n")
	put(t, root, "backend/b/b.go", "package b\n\nimport \"example.com/a\"\n\nconst B = a.A\n")
	t.Setenv("GOWORK", "off")
	const cmd = "go build -C backend/b ./..."
	tpWantRun(t, cmd, tpTerminal(t, newSet(t, root, executor.ModeImplement), cmd))
}

// Тест репозитория собирает модуль во временном каталоге: go.work копии к нему не относится.
func TestTerminalGoWorkDoesNotReachTempModule(t *testing.T) {
	root := t.TempDir()
	put(t, root, "go.work", "go 1.22\n\nuse .\n")
	put(t, root, "go.mod", "module example.com/m\n\ngo 1.22\n")
	put(t, root, "m_test.go", `package m

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBuildElsewhere(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"go.mod": "module example.com/x\n\ngo 1.22\n", "x.go": "package x\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := exec.Command("go", "build", "./...")
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
`)
	const cmd = "go test -count=1 ."
	tpWantRun(t, cmd, tpTerminal(t, newSet(t, root, executor.ModeImplement), cmd))
}
