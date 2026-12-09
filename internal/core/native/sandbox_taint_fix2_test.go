package native

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox, правки по ревью 334a16e: после заражения встроенный исполнитель
// завершает запуск ошибкой, не делая следующего запроса к модели (design §13).

type ntaintEnv struct{ calls int }

func (e *ntaintEnv) Run(context.Context, string, string, ...string) (proc.Result, error) {
	e.calls++
	return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")},
		errors.Join(errors.New("exit status 1"), fmt.Errorf("%w: sub/.git", sandbox.ErrTainted))
}

func (e *ntaintEnv) Check(context.Context) error { return nil }
func (e *ntaintEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func TestNativeStopsOnTaint(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu1", "terminal", `{"command":"go test ./..."}`))),
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu2", "terminal", `{"command":"git status"}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("готово"))),
	)
	env := &ntaintEnv{}
	req := testRequest(t, srv)
	req.Mode = executor.ModeImplement
	req.Sandbox = env
	res, err := testExecutor().Run(context.Background(), req)
	if !errors.Is(err, sandbox.ErrTainted) {
		t.Fatalf("запуск должен завершиться ошибкой заражения: res=%+v err=%v", res, err)
	}
	if f.count() != 1 {
		t.Fatalf("после заражения запросов к модели быть не должно: всего %d", f.count())
	}
	if env.calls != 1 {
		t.Fatalf("команд в среде: %d", env.calls)
	}
}
