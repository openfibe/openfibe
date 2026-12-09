package gate

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox, правки по ревью 334a16e: ошибка заражения не превращается
// в результат гейта ни при каком коде выхода и сроке (design §13).

func gtaintErr(cmdErr error) error {
	return errors.Join(cmdErr, fmt.Errorf("%w: sub/.git", sandbox.ErrTainted))
}

func TestGateSbxTaintWithRedExitIsError(t *testing.T) {
	env := &gsbxEnv{fn: func(context.Context) (proc.Result, error) {
		return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")}, gtaintErr(errors.New("exit status 1"))
	}}
	res, err := RunIn(context.Background(), env, "/w", "go test ./...", time.Minute)
	if !errors.Is(err, sandbox.ErrTainted) {
		t.Fatalf("красный гейт с заражением должен вернуть ошибку заражения: res=%+v err=%v", res, err)
	}
}

func TestGateSbxTaintWithGreenExitIsError(t *testing.T) {
	env := &gsbxEnv{fn: func(context.Context) (proc.Result, error) {
		return proc.Result{ExitCode: 0, Stdout: []byte("ok\n")}, gtaintErr(nil)
	}}
	if _, err := RunIn(context.Background(), env, "/w", "go test ./...", time.Minute); !errors.Is(err, sandbox.ErrTainted) {
		t.Fatalf("зелёный гейт с заражением должен вернуть ошибку заражения: %v", err)
	}
}

func TestGateSbxTaintWithTimeoutIsError(t *testing.T) {
	env := &gsbxEnv{fn: func(ctx context.Context) (proc.Result, error) {
		<-ctx.Done()
		return proc.Result{TimedOut: true, ExitCode: -1}, gtaintErr(ctx.Err())
	}}
	if _, err := RunIn(context.Background(), env, "/w", "sleep 60", 30*time.Millisecond); !errors.Is(err, sandbox.ErrTainted) {
		t.Fatalf("истёкший срок с заражением должен вернуть ошибку заражения: %v", err)
	}
}

func TestGateSbxPreflightTaintIsError(t *testing.T) {
	env := &gsbxEnv{fn: func(context.Context) (proc.Result, error) {
		return proc.Result{ExitCode: 1}, gtaintErr(errors.New("exit status 1"))
	}}
	if _, err := PreflightIn(context.Background(), env, "/w", ModeRedGreen, "go test ./...", time.Minute); !errors.Is(err, sandbox.ErrTainted) {
		t.Fatalf("предполётный гейт с заражением должен вернуть ошибку заражения: %v", err)
	}
}

func TestDQSandboxTaintedValue(t *testing.T) {
	if DQSandboxTainted != DQReason("DQ_SANDBOX_TAINTED") {
		t.Fatalf("DQSandboxTainted = %q", DQSandboxTainted)
	}
}
