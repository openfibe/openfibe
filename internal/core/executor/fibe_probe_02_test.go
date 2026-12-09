package executor_test

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// Зонд: неподключённые исполнители — английские ошибки; выбор по полю Executor.
func TestProbeDispatchNotWiredEnglish(t *testing.T) {
	ctx := context.Background()
	d := executor.Dispatch{}

	_, err := d.Run(ctx, executor.ExecRequest{Profile: config.Profile{Executor: config.ExecutorNative}})
	if err == nil || err.Error() != "native executor is not wired in" {
		t.Fatalf("native: %v", err)
	}
	_, err = d.Run(ctx, executor.ExecRequest{})
	if err == nil || err.Error() != "cli executor is not wired in" {
		t.Fatalf("cli: %v", err)
	}
}
