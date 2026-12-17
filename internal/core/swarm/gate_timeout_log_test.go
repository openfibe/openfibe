package swarm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
)

// Инцидент 2026-12-17: гейт, убитый по сроку до первой строки вывода, оставлял
// пустой c<N>.gate.log — причина провала не была видна.
func TestGateTimeoutIsInCandidateLog(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if err := os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644); err != nil {
			return executor.ExecResult{}, err
		}
		return executor.ExecResult{ExitCode: -1, TimedOut: true}, nil
	}}
	res, err := NewRunner(repo, exec).RunBestOfN(context.Background(), BestOfNOptions{
		TaskID:       "gate-timeout",
		TaskPrompt:   "почини Add",
		FrozenBase:   baseSHA,
		Manifest:     manifest,
		GateMode:     gate.ModeRedGreen,
		GateCmd:      "sleep 5",
		GateTimeout:  300 * time.Millisecond,
		LocalProfile: config.Profile{Name: "basalt", Family: "qwen", Lane: config.LaneFree, Model: "qwen4"},
		N:            1,
		OptimalJobs:  1,
	})
	if err != nil {
		t.Fatalf("RunBestOfN: %v", err)
	}
	if len(res) != 1 {
		t.Fatalf("кандидатов: %d", len(res))
	}
	c := res[0]
	if c.GatePassed || !c.TimedOut {
		t.Fatalf("кандидат: %+v", c)
	}
	if !strings.Contains(c.GateOutput, "gate timed out after 300ms") {
		t.Fatalf("в логе гейта нет срока: %q", c.GateOutput)
	}
}
