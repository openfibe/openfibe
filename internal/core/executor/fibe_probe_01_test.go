package executor_test

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

type probeExec struct{ n int }

func (p *probeExec) Run(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
	p.n++
	return executor.ExecResult{}, nil
}

// Зонд: nil выбранного исполнителя — ошибка без паники и без вызова другого.
func TestProbeDispatchNilSelected(t *testing.T) {
	other := &probeExec{}
	_, err := executor.Dispatch{CLI: other}.Run(context.Background(), executor.ExecRequest{Profile: config.Profile{Executor: "native"}})
	if err == nil {
		t.Fatal("ожидалась ошибка: Native не подключён")
	}
	_, err = executor.Dispatch{Native: other}.Run(context.Background(), executor.ExecRequest{})
	if err == nil {
		t.Fatal("ожидалась ошибка: CLI не подключён")
	}
	if other.n != 0 {
		t.Fatalf("чужой исполнитель вызван %d раз", other.n)
	}
}
