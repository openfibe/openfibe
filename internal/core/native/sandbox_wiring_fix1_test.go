package native

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox, правки по ревью 8d536ab (I3, design §15): встроенный исполнитель
// передаёт среду запроса инструменту terminal — в любом режиме.

type nwfEnv struct {
	mu    sync.Mutex
	calls [][]string
	dirs  []string
}

func (e *nwfEnv) Run(_ context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = append(e.calls, append([]string{name}, args...))
	e.dirs = append(e.dirs, dir)
	return proc.Result{Stdout: []byte("вывод-из-песочницы\n")}, nil
}

func (e *nwfEnv) Check(context.Context) error { return nil }
func (e *nwfEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func nwfRun(t *testing.T, mode executor.Mode, command string) (*nwfEnv, *fakeModel, executor.ExecRequest) {
	t.Helper()
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu1", "terminal", `{"command":"`+command+`"}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("готово"))),
	)
	env := &nwfEnv{}
	req := testRequest(t, srv)
	req.Mode = mode
	req.Sandbox = env
	if err := os.WriteFile(filepath.Join(req.WorkDir, "f.txt"), []byte("на-машине\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := testExecutor().Run(context.Background(), req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	return env, f, req
}

func TestNativePassesSandboxToTerminal(t *testing.T) {
	env, f, req := nwfRun(t, executor.ModeImplement, "go version")
	if len(env.calls) != 1 || !slices.Equal(env.calls[0], []string{"go", "version"}) {
		t.Fatalf("команда terminal не ушла в среду запроса: %v", env.calls)
	}
	// Корень набора инструментов — рабочая копия запроса с раскрытыми ссылками.
	want, err := filepath.EvalSymlinks(req.WorkDir)
	if err != nil {
		t.Fatal(err)
	}
	if env.dirs[0] != req.WorkDir && env.dirs[0] != want {
		t.Fatalf("каталог команды: %s, нужна рабочая копия запроса %s", env.dirs[0], req.WorkDir)
	}
	if f.count() != 2 {
		t.Fatalf("запросов к модели: %d", f.count())
	}
}

// Сценарий «Запрос только на чтение»: cat агента только чтения исполняется в контейнере.
func TestNativeReadOnlyCatGoesToSandbox(t *testing.T) {
	env, f, _ := nwfRun(t, executor.ModeReadOnly, "cat f.txt")
	if len(env.calls) != 1 || !slices.Equal(env.calls[0], []string{"cat", "f.txt"}) {
		t.Fatalf("cat агента только чтения не ушёл в среду: %v", env.calls)
	}
	if f.count() != 2 {
		t.Fatalf("запросов к модели: %d", f.count())
	}
	body := f.req(1)
	raw := lastResult(t, body)
	text, _ := raw["content"].(string)
	if !strings.Contains(text, "вывод-из-песочницы") || strings.Contains(text, "на-машине") {
		t.Fatalf("агент должен получить вывод из среды, а не с машины: %v", raw)
	}
}
