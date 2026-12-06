package testauthor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Битая символическая ссылка с именем *_test.go — в IgnoredFiles, не системная ошибка.
func TestProbe03BrokenSymlinkIgnored(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if err := os.Symlink("/nonexistent/target-xyz", filepath.Join(req.WorkDir, "dangling_test.go")); err != nil {
			t.Errorf("symlink: %v", err)
		}
		writeFile(t, filepath.Join(req.WorkDir, "calc_ta_test.go"), redTest)
		return executor.ExecResult{}, nil
	}}
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-p3", goGate))
	if err != nil {
		t.Fatalf("битая ссылка — не системная ошибка: %v", err)
	}
	if !a.Accepted {
		t.Fatalf("настоящий тест принят: %q", a.Failure)
	}
	ign := false
	for _, f := range a.IgnoredFiles {
		if f == "dangling_test.go" {
			ign = true
		}
	}
	if !ign {
		t.Fatalf("битая ссылка должна быть в IgnoredFiles: %v", a.IgnoredFiles)
	}
	for _, f := range a.Files {
		if f == "dangling_test.go" {
			t.Fatalf("ссылка в Files: %v", a.Files)
		}
	}
}
