package testauthor

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Каталог с именем *_test.go не обычный файл: в Files не попадает, попытка не принимается.
func TestProbe04DirNamedTestGoIgnored(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		writeFile(t, filepath.Join(req.WorkDir, "weird_test.go", "inner.txt"), "x\n")
		return executor.ExecResult{}, nil
	}}
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-p4", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if a.Accepted {
		t.Fatalf("попытка без тестов не принимается")
	}
	for _, f := range a.Files {
		if strings.HasPrefix(f, "weird_test.go") {
			t.Fatalf("каталог в Files: %v", a.Files)
		}
	}
}
