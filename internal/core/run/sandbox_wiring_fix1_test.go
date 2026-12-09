package run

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

// add-sandbox, правки по ревью 8d536ab (I3, design §15): среда доходит до гейтов
// fibe do и до шага test_author.

func TestSandboxDoTaskRunsGatesThroughEnv(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	env := &rsbxEnv{}
	spec := plDoSpec(repoDir, "sbx-do-gates")
	spec.Sandbox = env
	// Итог прогона здесь не важен: проверяется, что гейты подзадач пошли через среду.
	_, _ = NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if env.checks == 0 {
		t.Fatal("fibe do не проверил песочницу")
	}
	calls := env.snapshot()
	if len(calls) == 0 {
		t.Fatal("fibe do в режиме песочницы не запустил ни одного гейта через среду: Sandbox не дошёл до прогона подзадачи")
	}
	for _, c := range calls {
		if c.name != "sh" {
			t.Fatalf("через среду идёт команда гейта sh -c: %+v", c)
		}
	}
}

// rwfEnv отвечает вместо контейнера для прогона с шагом test_author: гейт зелёный,
// пока в рабочей копии нет теста автора или calc.go исправлен, иначе красный.
type rwfEnv struct {
	mu   sync.Mutex
	dirs []string
}

func (e *rwfEnv) Run(_ context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	e.dirs = append(e.dirs, dir)
	e.mu.Unlock()
	calc, _ := os.ReadFile(filepath.Join(dir, "calc.go"))
	_, statErr := os.Stat(filepath.Join(dir, taTestFile))
	if statErr != nil || strings.Contains(string(calc), "a + b") {
		return proc.Result{Stdout: []byte("ok из песочницы\n")}, nil
	}
	return proc.Result{ExitCode: 1, Stdout: []byte("--- FAIL: TestAddTA\nFAIL\n")}, nil
}

func (e *rwfEnv) Check(context.Context) error { return nil }
func (e *rwfEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func TestSandboxTestAuthorStepUsesEnv(t *testing.T) {
	repoDir := initDemoRepo(t)
	env := &rwfEnv{}
	rec := &taRecorder{}
	spec := taSpec(repoDir, "sbx-ta", SliderBalanced)
	spec.Sandbox = env
	if _, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	ta := taCalls(rec)
	if len(ta) == 0 {
		t.Fatal("шаг test_author не выполнялся: база должна быть зелёной через среду")
	}
	for _, q := range ta {
		if q.Sandbox != sandbox.Env(env) {
			t.Fatal("запрос test_author ушёл без среды песочницы")
		}
		// Гейт шага идёт в своей рабочей копии, имя которой начинается с имени копии автора.
		if !slices.ContainsFunc(env.dirs, func(d string) bool { return strings.HasPrefix(d, q.WorkDir) }) {
			t.Fatalf("гейт шага test_author не прошёл через среду (копия автора %s): %v", q.WorkDir, env.dirs)
		}
	}
	for _, q := range rec.calls(func(executor.ExecRequest) bool { return true }) {
		if q.Sandbox != sandbox.Env(env) {
			t.Fatalf("запрос исполнителю без среды песочницы: режим %s", q.Mode)
		}
	}
}
