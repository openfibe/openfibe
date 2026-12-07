package selector

import (
	"context"
	"errors"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Код 0 с неразбираемым ответом — прежняя ошибка разбора, не недоступность.
func TestFibeProbe06ZeroExitGarbageIsNotUnavailable(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{ExitCode: 0, ResultText: "не JSON"}, nil
	}}
	_, err := Judge(context.Background(), repo, exec, judgeOpts(sha))
	if err == nil {
		t.Fatal("ожидали ошибку разбора")
	}
	if errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("код 0 не должен давать недоступность: %v", err)
	}
}
