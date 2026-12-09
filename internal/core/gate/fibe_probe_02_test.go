package gate_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

type probeEnv struct {
	res proc.Result
	err error
}

func (e probeEnv) Run(context.Context, string, string, ...string) (proc.Result, error) {
	return e.res, e.err
}
func (probeEnv) Check(context.Context) error { return nil }
func (probeEnv) Info() sandbox.Info          { return sandbox.Info{} }

func TestProbeRunInRuntimeErrorIsError(t *testing.T) {
	env := probeEnv{res: proc.Result{ExitCode: 125}, err: fmt.Errorf("%w: нет образа", sandbox.ErrRuntime)}
	res, err := gate.RunIn(context.Background(), env, "/w", "true", time.Minute)
	if !errors.Is(err, sandbox.ErrRuntime) {
		t.Fatalf("ожидалась ошибка ErrRuntime, получено %v (%+v)", err, res)
	}
}

func TestProbeRunInRedResult(t *testing.T) {
	env := probeEnv{res: proc.Result{ExitCode: 3, Stdout: []byte("FAIL")}}
	res, err := gate.RunIn(context.Background(), env, "/w", "go test", time.Minute)
	if err != nil || res.Passed || res.ExitCode != 3 {
		t.Fatalf("%v %+v", err, res)
	}
}

func TestProbeRunInEmptyCommandAndNilEnv(t *testing.T) {
	if _, err := gate.RunIn(context.Background(), nil, t.TempDir(), "  ", time.Minute); err == nil {
		t.Fatal("пустая команда должна быть ошибкой")
	}
	res, err := gate.RunIn(context.Background(), nil, t.TempDir(), "exit 0", time.Minute)
	if err != nil || !res.Passed {
		t.Fatalf("nil env = машина: %v %+v", err, res)
	}
}
