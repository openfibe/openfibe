package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/stand"
)

func TestRunTaskEscalatesAfterRepairFailsAndRunsAdvisoryCritic(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prober := &stubProber{res: &stand.ProbeResult{
		ModelID:     "qwen/qwen4-35b-a3b",
		Family:      "qwen",
		OptimalJobs: 2,
		Known:       true,
	}}

	var paidImplCalls, advisoryCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		// 1. Локальный критик-консультант (ModeReadOnly на локальном профиле qwen).
		if req.Mode == executor.ModeReadOnly && req.Profile.Lane == config.LaneFree {
			atomic.AddInt32(&advisoryCalls, 1)
			return executor.ExecResult{ExitCode: 0, ResultText: "Совет: проверь переполнение int64"}, nil
		}
		// 2. Платная эскалация (ModeImplement на платном профиле claude-sonnet) — чинит Add!
		if req.Mode == executor.ModeImplement && req.Profile.Lane == config.LanePaid {
			atomic.AddInt32(&paidImplCalls, 1)
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
			return executor.ExecResult{ExitCode: 0, Turns: 2}, nil
		}
		// 3. Все локальные попытки (best_of_n и repair1) оставляют баг (гейт красный).
		return executor.ExecResult{ExitCode: 0, Turns: 1}, nil
	}}

	eng := NewEngine(exec, prober)
	rep, err := eng.RunTask(context.Background(), RunSpec{
		TaskID:      "esc-ok",
		RepoRoot:    repoDir,
		TaskPrompt:  "Почини Add",
		GateCmd:     "go test -count=1 ./...",
		GateMode:    gate.ModeRedGreen,
		FrozenTests: []string{"calc_test.go"},
		Slider:      SliderBalanced,
		N:           2,
		GateTimeout: 30 * time.Second,
		Config:      testConfig(),
	})
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали StatusReadyForReview после успешной эскалации, получили %s", rep.Status)
	}
	if !rep.Escalated || rep.Escalation == nil {
		t.Fatalf("ожидали Escalated=true и заполненный rep.Escalation")
	}
	if rep.AuthorFamily != "claude" {
		t.Fatalf("ожидали AuthorFamily=claude, получили %q", rep.AuthorFamily)
	}
	if atomic.LoadInt32(&paidImplCalls) != 1 {
		t.Fatalf("ожидали ровно 1 платную эскалацию, получили %d", paidImplCalls)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("ожидали PaidCalls=1 (судья не вызывался при 0 локальных зелёных, только escalate), получили %d", rep.PaidCalls)
	}
	if atomic.LoadInt32(&advisoryCalls) != 1 {
		t.Fatalf("ожидали 1 вызов локального критика-консультанта, получили %d", advisoryCalls)
	}
	if !strings.Contains(rep.AdvisoryCritic, "переполнение") {
		t.Fatalf("замечания критика-консультанта должны попасть в report.AdvisoryCritic, получили %q", rep.AdvisoryCritic)
	}
	for _, f := range []string{"escalate.patch", "escalate.gate.log", "advisory_critic.txt"} {
		if _, err := os.Stat(filepath.Join(rep.RunDir, f)); err != nil {
			t.Fatalf("не сохранён артефакт %s: %v", f, err)
		}
	}
}

func TestRunTaskNoEscalationInCheap(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prober := &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 2, Known: true}}

	var paidCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Profile.Lane == config.LanePaid {
			atomic.AddInt32(&paidCalls, 1)
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	eng := NewEngine(exec, prober)
	rep, err := eng.RunTask(context.Background(), RunSpec{
		TaskID:      "esc-cheap",
		RepoRoot:    repoDir,
		TaskPrompt:  "Почини Add",
		GateCmd:     "go test -count=1 ./...",
		GateMode:    gate.ModeRedGreen,
		FrozenTests: []string{"calc_test.go"},
		Slider:      SliderCheap,
		N:           2,
		GateTimeout: 30 * time.Second,
		Config:      testConfig(),
	})
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusNeedsHuman || rep.Escalated || rep.PaidCalls != 0 || atomic.LoadInt32(&paidCalls) != 0 {
		t.Fatalf("в --cheap эскалация запрещена: status=%s escalated=%v paid=%d", rep.Status, rep.Escalated, rep.PaidCalls)
	}
}

func TestRunTaskEscalatesAtMostOnce(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prober := &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 2, Known: true}}

	var paidCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Profile.Lane == config.LanePaid {
			atomic.AddInt32(&paidCalls, 1)
		}
		// Даже эскалация оставляет гейт красным.
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	eng := NewEngine(exec, prober)
	rep, err := eng.RunTask(context.Background(), RunSpec{
		TaskID:      "esc-once",
		RepoRoot:    repoDir,
		TaskPrompt:  "Почини Add",
		GateCmd:     "go test -count=1 ./...",
		GateMode:    gate.ModeRedGreen,
		FrozenTests: []string{"calc_test.go"},
		Slider:      SliderBalanced,
		N:           2,
		GateTimeout: 30 * time.Second,
		Config:      testConfig(),
	})
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusNeedsHuman || !rep.Escalated || atomic.LoadInt32(&paidCalls) != 1 {
		t.Fatalf("при провале эскалации должен быть ровно 1 платный вызов и NEEDS_HUMAN: status=%s escalated=%v paidCalls=%d", rep.Status, rep.Escalated, paidCalls)
	}
}

func TestRunTaskRespectsMaxPaidCallsBudget(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prober := &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 2, Known: true}}

	var paidImplCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Mode == executor.ModeReadOnly && req.Profile.Lane == config.LanePaid {
			// Судья возвращает all_incomplete, съедая единственный разрешённый платный вызов.
			return executor.ExecResult{
				StructuredOutput: []byte(`{"verdict":"all_incomplete","winner":"","candidates":[{"id":"A","status":"incomplete","defects":["неполно"]}],"summary":"неполно"}`),
			}, nil
		}
		if req.Mode == executor.ModeImplement && req.Profile.Lane == config.LanePaid {
			atomic.AddInt32(&paidImplCalls, 1)
		}
		if strings.Contains(req.Prompt, "Findings of the previous check") {
			// repair(1) проваливает гейт.
			return executor.ExecResult{ExitCode: 0}, nil
		}
		// Локальные кандидаты проходят гейт, но не принимаются судьёй.
		_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	eng := NewEngine(exec, prober)
	rep, err := eng.RunTask(context.Background(), RunSpec{
		TaskID:       "esc-budget",
		RepoRoot:     repoDir,
		TaskPrompt:   "Почини Add",
		GateCmd:      "go test -count=1 ./...",
		GateMode:     gate.ModeRedGreen,
		FrozenTests:  []string{"calc_test.go"},
		Slider:       SliderBalanced,
		N:            2,
		MaxPaidCalls: 1, // хватает только на 1 вызов судьи, на эскалацию лимита уже нет
		GateTimeout:  30 * time.Second,
		Config:       testConfig(),
	})
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusNeedsHuman || rep.Escalated || atomic.LoadInt32(&paidImplCalls) != 0 || rep.PaidCalls > 1 {
		t.Fatalf("потолок MaxPaidCalls=1 нарушен: status=%s escalated=%v paid=%d paidImpl=%d", rep.Status, rep.Escalated, rep.PaidCalls, paidImplCalls)
	}
}
