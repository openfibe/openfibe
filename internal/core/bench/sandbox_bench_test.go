package bench

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox: среда исполнения в бенче (design §6).

type bsbxEnv struct {
	checks   int
	checkErr error
}

func (e *bsbxEnv) Run(context.Context, string, string, ...string) (proc.Result, error) {
	return proc.Result{}, nil
}

func (e *bsbxEnv) Check(context.Context) error {
	e.checks++
	return e.checkErr
}

func (e *bsbxEnv) Info() sandbox.Info { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func TestBenchSandboxPassedToEveryTask(t *testing.T) {
	src, base, commit := brunSource(t)
	stub := &brunStub{}
	opts := brunOpts(t, src)
	env := &bsbxEnv{}
	opts.Sandbox = env
	if _, err := Run(context.Background(), stub, brunTasks(base, commit, "t1", "t2"), opts); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(stub.specs) != 2 {
		t.Fatalf("прогнано задач: %d", len(stub.specs))
	}
	for _, spec := range stub.specs {
		if spec.Sandbox != sandbox.Env(env) {
			t.Fatalf("задача %s прогнана без среды песочницы", spec.TaskID)
		}
	}
	if env.checks != 1 {
		t.Fatalf("бенч проверяет песочницу один раз, проверил %d", env.checks)
	}
}

func TestBenchSandboxCheckFailsBeforeFirstTask(t *testing.T) {
	src, base, commit := brunSource(t)
	stub := &brunStub{}
	opts := brunOpts(t, src)
	opts.Sandbox = &bsbxEnv{checkErr: errors.New("образ golang:1.27 не найден: выполните docker pull golang:1.27")}
	_, err := Run(context.Background(), stub, brunTasks(base, commit, "t1", "t2"), opts)
	if err == nil || !strings.Contains(err.Error(), "golang:1.27") {
		t.Fatalf("отказ песочницы должен завершать бенч ошибкой с именем образа: %v", err)
	}
	if len(stub.specs) != 0 {
		t.Fatalf("задачи прогнаны при отказе песочницы: %d", len(stub.specs))
	}
	if _, statErr := os.Stat(opts.OutDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("каталог бенча создан при отказе песочницы (stat: %v)", statErr)
	}
}

func TestBenchWithoutSandbox(t *testing.T) {
	src, base, commit := brunSource(t)
	stub := &brunStub{}
	if _, err := Run(context.Background(), stub, brunTasks(base, commit, "t1"), brunOpts(t, src)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if stub.specs[0].Sandbox != nil {
		t.Fatal("без песочницы среда в задаче должна быть пустой")
	}
}
