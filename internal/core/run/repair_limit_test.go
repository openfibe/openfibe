package run

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/stand"
)

func TestRepairDeadline(t *testing.T) {
	var calls atomic.Int32
	eng := NewEngine(&stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if calls.Add(1) > 1 {
			<-ctx.Done()
			return executor.ExecResult{}, ctx.Err()
		}
		return executor.ExecResult{}, nil
	}}, &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 1, Known: true}})
	rep, e := eng.RunTask(context.Background(), RunSpec{TaskID: "deadline", RepoRoot: initDemoRepo(t), TaskPrompt: "fix Add", GateCmd: "go test -count=1 ./...", GateMode: gate.ModeRedGreen, FrozenTests: []string{"calc_test.go"}, Slider: SliderBalanced, N: 1, RepairTimeout: 200 * time.Millisecond, Config: testConfig()})
	if e != nil || rep.Status != StatusNeedsHuman || !rep.RepairTimedOut || rep.Escalated || rep.RepairError != "repair timed out after 200ms" {
		t.Fatal(rep, e)
	}
}
