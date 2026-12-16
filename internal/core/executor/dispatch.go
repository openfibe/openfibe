package executor

import (
	"context"
	"fmt"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Dispatch выбирает исполнителя профиля (Profile.ExecutorName): native — нативный
// цикл, cli — CLIExecutor. Профиль kind api всегда идёт в Native независимо от поля
// executor (advisory-reviewers §4), а codex_sub — в Codex (codex-subscription §1).
type Dispatch struct {
	CLI    Executor
	Native Executor
	Codex  Executor
}

// Run передаёт запрос выбранному исполнителю; неподключённый исполнитель — ошибка.
func (d Dispatch) Run(ctx context.Context, req ExecRequest) (ExecResult, error) {
	if req.Profile.Kind == config.KindCodexSub {
		if d.Codex == nil {
			return ExecResult{}, fmt.Errorf("codex executor is not wired in")
		}
		return d.Codex.Run(ctx, req)
	}
	if req.Profile.Kind == config.KindAPI || req.Profile.ExecutorName() == config.ExecutorNative {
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
