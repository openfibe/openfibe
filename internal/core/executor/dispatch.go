package executor

import (
	"context"
	"fmt"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Dispatch выбирает исполнителя по полю профиля Profile.Executor:
// native — нативный цикл, cli (и пустое значение) — CLIExecutor. Профиль kind api
// всегда идёт в Native независимо от поля executor (advisory-reviewers §4).
type Dispatch struct {
	CLI    Executor
	Native Executor
}

// Run передаёт запрос выбранному исполнителю; неподключённый исполнитель — ошибка.
func (d Dispatch) Run(ctx context.Context, req ExecRequest) (ExecResult, error) {
	if req.Profile.Kind == config.KindAPI || req.Profile.Executor == config.ExecutorNative {
		if d.Native == nil {
			return ExecResult{}, fmt.Errorf("native executor is not wired in")
		}
		return d.Native.Run(ctx, req)
	}
	if d.CLI == nil {
		return ExecResult{}, fmt.Errorf("cli executor is not wired in")
	}
	return d.CLI.Run(ctx, req)
}
