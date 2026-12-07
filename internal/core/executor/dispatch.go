package executor

import (
	"context"
	"fmt"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Dispatch выбирает исполнителя по полю профиля Profile.Executor:
// native — нативный цикл, cli (и пустое значение) — CLIExecutor.
type Dispatch struct {
	CLI    Executor
	Native Executor
}

// Run передаёт запрос выбранному исполнителю; неподключённый исполнитель — ошибка.
func (d Dispatch) Run(ctx context.Context, req ExecRequest) (ExecResult, error) {
	if req.Profile.Executor == config.ExecutorNative {
		if d.Native == nil {
			return ExecResult{}, fmt.Errorf("исполнитель native не подключён")
		}
		return d.Native.Run(ctx, req)
	}
	if d.CLI == nil {
		return ExecResult{}, fmt.Errorf("исполнитель cli не подключён")
	}
	return d.CLI.Run(ctx, req)
}
