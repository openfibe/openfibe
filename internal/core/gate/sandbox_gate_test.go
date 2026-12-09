package gate

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox: гейт в заданной среде исполнения (design §5).

type gsbxCall struct {
	dir  string
	name string
	args []string
}

type gsbxEnv struct {
	mu    sync.Mutex
	calls []gsbxCall
	fn    func(ctx context.Context) (proc.Result, error)
}

func (e *gsbxEnv) Run(ctx context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	e.calls = append(e.calls, gsbxCall{dir: dir, name: name, args: slices.Clone(args)})
	e.mu.Unlock()
	return e.fn(ctx)
}

func (e *gsbxEnv) Check(context.Context) error { return nil }

func (e *gsbxEnv) Info() sandbox.Info { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func TestGateSbxRunInUsesEnv(t *testing.T) {
	env := &gsbxEnv{fn: func(context.Context) (proc.Result, error) {
		return proc.Result{Stdout: []byte("ok\n")}, nil
	}}
	res, err := RunIn(context.Background(), env, "/r/wt/c1", "go test ./...", time.Minute)
	if err != nil {
		t.Fatalf("RunIn: %v", err)
	}
	if !res.Passed || !strings.Contains(res.Output, "ok") {
		t.Fatalf("результат: %+v", res)
	}
	if len(env.calls) != 1 {
		t.Fatalf("ожидался один вызов среды, получено %d", len(env.calls))
	}
	c := env.calls[0]
	if c.dir != "/r/wt/c1" || c.name != "sh" || !slices.Equal(c.args, []string{"-c", "go test ./..."}) {
		t.Fatalf("команда среды: %+v", c)
	}
}

func TestGateSbxRedIsResult(t *testing.T) {
	env := &gsbxEnv{fn: func(context.Context) (proc.Result, error) {
		return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")}, errors.New("exit status 1")
	}}
	res, err := RunIn(context.Background(), env, "/w", "go test ./...", time.Minute)
	if err != nil {
		t.Fatalf("красный гейт — результат, а не ошибка: %v", err)
	}
	if res.Passed || res.ExitCode != 1 || !strings.Contains(res.Output, "FAIL") {
		t.Fatalf("результат: %+v", res)
	}
}

func TestGateSbxRuntimeFailureIsError(t *testing.T) {
	env := &gsbxEnv{fn: func(context.Context) (proc.Result, error) {
		return proc.Result{ExitCode: 125}, fmt.Errorf("%w: no such image", sandbox.ErrRuntime)
	}}
	res, err := RunIn(context.Background(), env, "/w", "go test ./...", time.Minute)
	if !errors.Is(err, sandbox.ErrRuntime) {
		t.Fatalf("сбой рантайма должен вернуться ошибкой: res=%+v err=%v", res, err)
	}
	if !strings.Contains(err.Error(), "no such image") {
		t.Fatalf("в ошибке нет текста рантайма: %v", err)
	}
}

func TestGateSbxTimeoutIsResult(t *testing.T) {
	env := &gsbxEnv{fn: func(ctx context.Context) (proc.Result, error) {
		<-ctx.Done()
		return proc.Result{TimedOut: true, ExitCode: -1}, ctx.Err()
	}}
	res, err := RunIn(context.Background(), env, "/w", "sleep 60", 30*time.Millisecond)
	if err != nil {
		t.Fatalf("истёкший срок — результат, а не ошибка: %v", err)
	}
	if !res.TimedOut || res.Passed {
		t.Fatalf("результат: %+v", res)
	}
}

func TestGateSbxNilEnvIsHost(t *testing.T) {
	res, err := RunIn(context.Background(), nil, t.TempDir(), "echo hi", time.Minute)
	if err != nil || !res.Passed || !strings.Contains(res.Output, "hi") {
		t.Fatalf("RunIn без среды: %+v, err=%v", res, err)
	}
}

func TestGateSbxPreflightInUsesEnv(t *testing.T) {
	env := &gsbxEnv{fn: func(context.Context) (proc.Result, error) {
		return proc.Result{ExitCode: 1}, errors.New("exit status 1")
	}}
	if _, err := PreflightIn(context.Background(), env, "/w", ModeRedGreen, "go test ./...", time.Minute); err != nil {
		t.Fatalf("красная база в red_green — норма: %v", err)
	}
	if len(env.calls) != 1 {
		t.Fatalf("предполётный гейт должен пройти через среду: %d вызовов", len(env.calls))
	}

	green := &gsbxEnv{fn: func(context.Context) (proc.Result, error) { return proc.Result{}, nil }}
	if _, err := PreflightIn(context.Background(), green, "/w", ModeRedGreen, "go test ./...", time.Minute); !errors.Is(err, ErrBaseGreen) {
		t.Fatalf("зелёная база в red_green: %v", err)
	}
}
