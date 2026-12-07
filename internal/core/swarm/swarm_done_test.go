package swarm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
)

// fix-select-cli: итог кандидата не сообщается при системной ошибке исполнителя.
func TestBestOfNNoCandidateDoneOnExecutorError(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if strings.Contains(req.SystemAppend, "contract") {
			return executor.ExecResult{}, errors.New("запуск агента: нет бинарника")
		}
		if err := os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644); err != nil {
			return executor.ExecResult{}, err
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	var mu sync.Mutex
	var done []CandidateResult
	_, err := NewRunner(repo, exec).RunBestOfN(context.Background(), BestOfNOptions{
		TaskID:       "done-err",
		TaskPrompt:   "почини Add",
		FrozenBase:   baseSHA,
		Manifest:     manifest,
		GateMode:     gate.ModeRedGreen,
		GateCmd:      "go test -count=1 ./...",
		GateTimeout:  30 * time.Second,
		LocalProfile: config.Profile{Name: "basalt", Family: "qwen", Lane: config.LaneFree, Model: "qwen4"},
		N:            3,
		OptimalJobs:  1,
		OnCandidateDone: func(c CandidateResult) {
			mu.Lock()
			done = append(done, c)
			mu.Unlock()
		},
	})
	if err == nil {
		t.Fatalf("системная ошибка кандидата должна возвращаться из RunBestOfN")
	}
	for _, c := range done {
		if c.Index == 0 || c.Lens == "" {
			t.Fatalf("итог с нулевым номером или пустым ракурсом: %+v", c)
		}
		if c.Lens == LensContract {
			t.Fatalf("упавший кандидат contract не должен сообщать итог: %+v", c)
		}
	}
}
