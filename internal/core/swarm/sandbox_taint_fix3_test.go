package swarm

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox, правка по ревью 1c143e8: текст ошибки заражения (с путём остатка
// карантина, если он есть) попадает в вывод гейта кандидата — оттуда в
// c<N>.gate.log прогона (design §13).

func TestSwarmGateTaintTextInGateOutput(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	env := &staintEnv{taintSuffix: "-c1"}
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{}, staintFix(req)
	}}
	res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), staintOpts(baseSHA, manifest, env, "taint3-gate"))
	if err != nil {
		t.Fatalf("заражение одного кандидата не должно ронять рой: %v", err)
	}
	if len(res) != 2 || res[0].DQ != gate.DQSandboxTainted {
		t.Fatalf("c1 должен получить DQ_SANDBOX_TAINTED: %+v", res)
	}
	out := res[0].GateOutput
	if !strings.Contains(out, sandbox.ErrTainted.Error()) || !strings.Contains(out, "sub/.git") {
		t.Fatalf("вывод гейта заражённого кандидата должен содержать текст ошибки заражения:\n%s", out)
	}
	if !strings.Contains(out, "FAIL") {
		t.Fatalf("вывод самой команды гейта потерян:\n%s", out)
	}
}

func TestSwarmExecutorTaintTextInGateOutput(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	env := &staintEnv{}
	const leftover = "остаток карантина: /r/.fibe/wt/t-c1.tainted-0123456789abcdef"
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if strings.Contains(req.SystemAppend, "surgical") {
			return executor.ExecResult{IsError: true}, fmt.Errorf("исполнитель native: %w: n/.git; %s", sandbox.ErrTainted, leftover)
		}
		return executor.ExecResult{}, staintFix(req)
	}}
	res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), staintOpts(baseSHA, manifest, env, "taint3-exec"))
	if err != nil {
		t.Fatalf("заражение одного кандидата не должно ронять рой: %v", err)
	}
	if len(res) != 2 || res[0].DQ != gate.DQSandboxTainted {
		t.Fatalf("c1 должен получить DQ_SANDBOX_TAINTED: %+v", res)
	}
	if out := res[0].GateOutput; !strings.Contains(out, sandbox.ErrTainted.Error()) || !strings.Contains(out, leftover) {
		t.Fatalf("вывод гейта заражённого кандидата должен содержать текст ошибки заражения с остатком:\n%s", out)
	}
}
