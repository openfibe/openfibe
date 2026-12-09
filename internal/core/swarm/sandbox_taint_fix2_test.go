package swarm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox, правки по ревью 334a16e: заражение рабочей копии кандидата —
// его дисквалификация DQ_SANDBOX_TAINTED, а не системная ошибка роя (design §13).

// staintEnv — гейт зелёный у всех, кроме кандидата, чья рабочая копия кончается
// на taintSuffix: у него — ошибка заражения.
type staintEnv struct {
	mu          sync.Mutex
	taintSuffix string
	dirs        []string
}

func (e *staintEnv) Run(_ context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	e.dirs = append(e.dirs, dir)
	e.mu.Unlock()
	if e.taintSuffix != "" && strings.HasSuffix(dir, e.taintSuffix) {
		return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")},
			errors.Join(errors.New("exit status 1"), fmt.Errorf("%w: sub/.git", sandbox.ErrTainted))
	}
	return proc.Result{Stdout: []byte("ok\n")}, nil
}

func (e *staintEnv) Check(context.Context) error { return nil }
func (e *staintEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func staintOpts(baseSHA string, manifest *gate.Manifest, env sandbox.Env, id string) BestOfNOptions {
	return BestOfNOptions{
		TaskID:       id,
		TaskPrompt:   "почини Add",
		FrozenBase:   baseSHA,
		Manifest:     manifest,
		GateMode:     gate.ModeRedGreen,
		GateCmd:      "go test -count=1 ./...",
		GateTimeout:  30 * time.Second,
		LocalProfile: config.Profile{Name: "basalt", Family: "qwen", Lane: config.LaneFree, Model: "qwen4"},
		N:            2,
		OptimalJobs:  2,
		Sandbox:      env,
	}
}

func staintFix(req executor.ExecRequest) error {
	return os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
}

func TestSwarmGateTaintDisqualifiesCandidate(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	env := &staintEnv{taintSuffix: "-c1"}
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{}, staintFix(req)
	}}
	res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), staintOpts(baseSHA, manifest, env, "taint-gate"))
	if err != nil {
		t.Fatalf("заражение одного кандидата не должно ронять рой: %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("результатов: %d", len(res))
	}
	if res[0].DQ != gate.DQSandboxTainted || res[0].GatePassed {
		t.Fatalf("c1 должен получить DQ_SANDBOX_TAINTED: %+v", res[0])
	}
	if res[1].DQ != "" || !res[1].GatePassed {
		t.Fatalf("c2 должен остаться зелёным кандидатом: %+v", res[1])
	}
}

func TestSwarmExecutorTaintDisqualifiesWithoutDiffAndGate(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	env := &staintEnv{}
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if strings.Contains(req.SystemAppend, "surgical") {
			// Исполнитель c1 сообщил о заражении: его копия уведена в карантин.
			quarantine := req.WorkDir + ".tainted-0123456789abcdef"
			if mvErr := os.Rename(req.WorkDir, quarantine); mvErr != nil {
				t.Errorf("карантин: %v", mvErr)
			}
			t.Cleanup(func() { _ = os.RemoveAll(quarantine) })
			return executor.ExecResult{IsError: true}, fmt.Errorf("исполнитель native: %w: sub/.git", sandbox.ErrTainted)
		}
		return executor.ExecResult{}, staintFix(req)
	}}
	res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), staintOpts(baseSHA, manifest, env, "taint-exec"))
	if err != nil {
		t.Fatalf("заражение одного кандидата не должно ронять рой: %v", err)
	}
	if len(res) != 2 || res[0].DQ != gate.DQSandboxTainted {
		t.Fatalf("c1 должен получить DQ_SANDBOX_TAINTED: %+v", res)
	}
	if res[0].Patch != "" || res[0].GatePassed {
		t.Fatalf("у заражённого кандидата дифф не снимается и гейт не идёт: %+v", res[0])
	}
	for _, d := range env.dirs {
		if strings.HasSuffix(d, "-c1") {
			t.Fatalf("гейт заражённого кандидата запущен: %v", env.dirs)
		}
	}
	if res[1].DQ != "" || !res[1].GatePassed {
		t.Fatalf("c2 должен остаться зелёным кандидатом: %+v", res[1])
	}
}
