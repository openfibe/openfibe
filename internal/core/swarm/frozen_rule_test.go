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

// candidate-guardrails: правило о замороженных тестах в инструкции исполнителя кода.

const frtTask = "Add tests to calc_test.go"

func frtCheck(t *testing.T, who string, req executor.ExecRequest) {
	t.Helper()
	for _, want := range []string{"*_test.go", "testdata", "base commit", "must not be changed or deleted", "takes precedence over the task text", "new *_test.go file"} {
		if !strings.Contains(req.SystemAppend, want) {
			t.Errorf("%s: в инструкции нет %q:\n%s", who, want, req.SystemAppend)
		}
	}
	if !strings.HasPrefix(req.SystemAppend, "Angle ") {
		t.Errorf("%s: инструкция должна начинаться с ракурса:\n%s", who, req.SystemAppend)
	}
}

func TestFrozenRuleReachesCodeAuthors(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	var reqs []executor.ExecRequest
	exec := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		reqs = append(reqs, req) // optimal_jobs = 1: вызовы последовательны
		return executor.ExecResult{}, os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
	}}
	opts := BestOfNOptions{
		TaskID:       "frozenrule",
		TaskPrompt:   frtTask,
		FrozenBase:   baseSHA,
		Manifest:     manifest,
		GateMode:     gate.ModeRedGreen,
		GateCmd:      "go test -count=1 ./...",
		GateTimeout:  time.Minute,
		LocalProfile: config.Profile{Name: "basalt", Family: "qwen", Lane: config.LaneFree, Model: "qwen4"},
		N:            3,
		OptimalJobs:  1,
	}
	r := NewRunner(repo, exec)
	if _, err := r.RunBestOfN(context.Background(), opts); err != nil {
		t.Fatalf("RunBestOfN: %v", err)
	}
	if len(reqs) != 3 {
		t.Fatalf("ожидали 3 запроса, получили %d", len(reqs))
	}
	for _, req := range reqs {
		frtCheck(t, "кандидат", req)
		if req.Prompt != frtTask {
			t.Errorf("текст задачи изменён: %q", req.Prompt)
		}
	}
	reqs = nil
	if _, err := r.RunRepair(context.Background(), RepairOptions{Base: opts, Feedback: "gate is red", RepairIndex: 4}); err != nil {
		t.Fatalf("RunRepair: %v", err)
	}
	if len(reqs) != 1 {
		t.Fatalf("ожидали 1 запрос дожима, получили %d", len(reqs))
	}
	frtCheck(t, "дожим", reqs[0])
	reqs = nil
	paid := config.Profile{Name: "sonnet", Family: "claude", Lane: config.LanePaid, Model: "sonnet"}
	if _, err := r.RunEscalate(context.Background(), EscalateOptions{Base: opts, PaidProfile: paid, Feedback: "gate is red"}); err != nil {
		t.Fatalf("RunEscalate: %v", err)
	}
	if len(reqs) != 1 {
		t.Fatalf("ожидали 1 запрос эскалации, получили %d", len(reqs))
	}
	frtCheck(t, "эскалация", reqs[0])
}
