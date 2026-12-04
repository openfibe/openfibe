package run

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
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

type stubProber struct {
	res *stand.ProbeResult
	err error
}

func (p *stubProber) Probe(ctx context.Context, prof config.Profile) (*stand.ProbeResult, error) {
	return p.res, p.err
}

type stubExecutor struct {
	fn func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
}

func (s *stubExecutor) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	return s.fn(ctx, req)
}

func initDemoRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitRun := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	gitRun("init", "-q", "-b", "main")
	gitRun("config", "user.name", "test")
	gitRun("config", "user.email", "test@local")

	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/demo\n\ngo 1.22\n")
	write("calc.go", "package demo\n\nfunc Add(a, b int) int { return a - b }\n")
	gitRun("add", "-A")
	gitRun("commit", "-qm", "initial")

	// Незакоммиченный красный тест в рабочем дереве (сценарий dogfooding).
	write("calc_test.go", "package demo\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) { if Add(2, 3) != 5 { t.Fatal(\"fail\") } }\n")
	return dir
}

func testConfig() *config.Config {
	return &config.Config{
		DefaultLocal: "basalt",
		DefaultPaid:  "claude-sonnet",
		Profiles: map[string]config.Profile{
			"basalt": {
				Name:    "basalt",
				Kind:    config.KindLocalStand,
				Family:  "qwen",
				Lane:    config.LaneFree,
				BaseURL: "http://127.0.0.1:8004",
			},
			"claude-sonnet": {
				Name:   "claude-sonnet",
				Kind:   config.KindClaudeSub,
				Family: "claude",
				Lane:   config.LanePaid,
				Model:  "sonnet",
			},
		},
	}
}

func TestRunTaskEndToEndWithJudgeAndArtifacts(t *testing.T) {
	repoDir := initDemoRepo(t)
	prober := &stubProber{res: &stand.ProbeResult{
		ModelID:     "qwen/qwen4-35b-a3b",
		Family:      "qwen",
		OptimalJobs: 3,
		Known:       true,
	}}

	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Mode == executor.ModeReadOnly {
			// Судья выбирает Candidate B (более полный, хоть и длиннее).
			raw, _ := json.Marshal(map[string]any{
				"verdict": "winner",
				"winner":  "B",
				"candidates": []map[string]any{
					{"id": "A", "status": "incomplete", "defects": []string{"срезка"}},
					{"id": "B", "status": "complete", "defects": []string{}},
				},
				"summary": "B корректнее",
			})
			return executor.ExecResult{StructuredOutput: raw}, nil
		}
		if strings.Contains(req.SystemAppend, "surgical") {
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
		} else {
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\n// Add складывает два числа.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n"), 0o644)
		}
		return executor.ExecResult{ExitCode: 0, Turns: 3, InputTokens: 500, OutputTokens: 100}, nil
	}}

	eng := NewEngine(exec, prober)
	rep, err := eng.RunTask(context.Background(), RunSpec{
		TaskID:      "e2e-1",
		RepoRoot:    repoDir,
		TaskPrompt:  "Почини функцию Add",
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
	if rep.Status != StatusReadyForReview || rep.Branch != "fibe/e2e-1" || rep.WinnerIndex != 2 {
		t.Fatalf("неожиданный отчёт: status=%s branch=%s winner=%d", rep.Status, rep.Branch, rep.WinnerIndex)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("ожидали ровно 1 платный вызов (judge), получили %d", rep.PaidCalls)
	}
	for _, f := range []string{"report.json", "judge.json", "c1.patch", "c2.patch", "c1.gate.log", "c2.gate.log"} {
		if _, err := os.Stat(filepath.Join(rep.RunDir, f)); err != nil {
			t.Fatalf("не сохранён артефакт %s: %v", f, err)
		}
	}
}

func TestRunTaskRepairAfterAllIncomplete(t *testing.T) {
	repoDir := initDemoRepo(t)
	prober := &stubProber{res: &stand.ProbeResult{
		ModelID:     "qwen/qwen4-35b-a3b",
		Family:      "qwen",
		OptimalJobs: 2,
		Known:       true,
	}}

	var judgeCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Mode == executor.ModeReadOnly {
			n := atomic.AddInt32(&judgeCalls, 1)
			if n == 1 {
				raw, _ := json.Marshal(map[string]any{
					"verdict": "all_incomplete",
					"winner":  "",
					"candidates": []map[string]any{
						{"id": "A", "status": "incomplete", "defects": []string{"добавь проверку переполнения"}},
					},
					"summary": "нужен дожим",
				})
				return executor.ExecResult{StructuredOutput: raw}, nil
			}
			raw, _ := json.Marshal(map[string]any{
				"verdict": "winner",
				"winner":  "A",
				"candidates": []map[string]any{
					{"id": "A", "status": "complete", "defects": []string{}},
				},
				"summary": "repair закрыл дефект",
			})
			return executor.ExecResult{StructuredOutput: raw}, nil
		}
		_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	eng := NewEngine(exec, prober)
	rep, err := eng.RunTask(context.Background(), RunSpec{
		TaskID:      "e2e-rep",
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
		t.Fatalf("RunTask repair: %v", err)
	}
	if rep.Repair == nil || rep.Status != StatusReadyForReview || rep.PaidCalls != 2 {
		t.Fatalf("ожидали repair + 2 вызова судьи + READY_FOR_REVIEW, получили status=%s paid=%d repair=%v", rep.Status, rep.PaidCalls, rep.Repair != nil)
	}
}
