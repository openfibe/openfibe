package swarm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Замороженные тесты change'а workspace-boundaries: потерянная рабочая копия —
// дисквалификация одного кандидата, а не ошибка роя.

func TestSwarmLostWorkspaceDisqualifiesCandidate(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if strings.Contains(req.SystemAppend, "surgical") {
			return executor.ExecResult{Turns: 7, RawOutput: []byte("{}")}, os.RemoveAll(req.WorkDir)
		}
		return executor.ExecResult{}, staintFix(req)
	}}
	res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), staintOpts(baseSHA, manifest, nil, "lost-dir"))
	if err != nil {
		t.Fatalf("потерянная копия одного кандидата не должна ронять рой: %v", err)
	}
	if len(res) != 2 || res[0].DQ != gate.DQWorkspaceLost || res[0].GatePassed {
		t.Fatalf("c1 должен получить DQ_WORKSPACE_LOST: %+v", res)
	}
	if string(gate.DQWorkspaceLost) != "DQ_WORKSPACE_LOST" {
		t.Fatalf("имя дисквалификации: %q", gate.DQWorkspaceLost)
	}
	if !strings.Contains(res[0].GateOutput, gitx.ErrWorkspaceLost.Error()) {
		t.Fatalf("вывод гейта c1 должен содержать текст ошибки: %q", res[0].GateOutput)
	}
	if res[0].Turns != 7 || string(res[0].RawOutput) != "{}" || res[0].Index != 1 {
		t.Fatalf("данные о работе исполнителя потеряны: %+v", res[0])
	}
	if res[1].DQ != "" || !res[1].GatePassed {
		t.Fatalf("c2 должен остаться зелёным: %+v", res[1])
	}
}

func TestSwarmCandidateWithoutGitFileKeepsOwnPatch(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	if err := os.WriteFile(filepath.Join(repo.Root, "notes.txt"), []byte("заметки\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if err := staintFix(req); err != nil {
			return executor.ExecResult{}, err
		}
		return executor.ExecResult{}, os.Remove(filepath.Join(req.WorkDir, ".git"))
	}}
	opts := staintOpts(baseSHA, manifest, nil, "lost-git")
	opts.N, opts.OptimalJobs = 1, 1
	res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].DQ != "" || !res[0].GatePassed {
		t.Fatalf("кандидат должен быть зелёным: %+v", res)
	}
	if !strings.Contains(res[0].Patch, "return a + b") || strings.Contains(res[0].Patch, "notes.txt") {
		t.Fatalf("патч кандидата:\n%s", res[0].Patch)
	}
}
