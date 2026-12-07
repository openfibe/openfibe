package testauthor

import (
	"context"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// fix-agent-files: промпт test_author запрещает символические ссылки.
func TestPromptForbidsSymlinks(t *testing.T) {
	repoDir, base := initRepo(t)
	var prompt string
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		prompt = req.Prompt
		return executor.ExecResult{}, nil
	}}
	_, _ = Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-prompt-links", goGate))
	if !strings.Contains(prompt, "Не создавай символические ссылки") {
		t.Fatalf("промпт должен запрещать символические ссылки:\n%s", prompt)
	}
}
