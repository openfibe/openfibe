package swarm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
)

// Замороженные тесты change'а candidate-diff-failure: сломанная копия одного
// кандидата не обрывает рой.

// dfSwarm запускает рой из двух кандидатов: оба чинят Add, первый затем портит копию.
func dfSwarm(t *testing.T, id string, spoil func(dir string) error) []CandidateResult {
	t.Helper()
	repo, baseSHA, manifest := initSwarmRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if err := staintFix(req); err != nil || !strings.Contains(req.SystemAppend, "surgical") {
			return executor.ExecResult{}, err
		}
		return executor.ExecResult{Turns: 7, RawOutput: []byte("{}")}, spoil(req.WorkDir)
	}}
	res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), staintOpts(baseSHA, manifest, nil, id))
	if err != nil {
		t.Fatalf("сломанная копия одного кандидата не должна ронять рой: %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("результатов: %d", len(res))
	}
	if res[1].DQ != "" || !res[1].GatePassed {
		t.Fatalf("c2 должен остаться зелёным: %+v", res[1])
	}
	return res
}

func TestSwarmDiffFailureDisqualifiesCandidate(t *testing.T) {
	res := dfSwarm(t, "diff-failed", func(dir string) error {
		return exec.Command("git", "-C", dir, "init", "-q", "sub").Run()
	})
	if res[0].DQ != gate.DQDiffFailed || res[0].GatePassed {
		t.Fatalf("c1 должен получить DQ_DIFF_FAILED: %+v", res[0])
	}
	if string(gate.DQDiffFailed) != "DQ_DIFF_FAILED" {
		t.Fatalf("имя дисквалификации: %q", gate.DQDiffFailed)
	}
	if !strings.Contains(res[0].GateOutput, "sub/") {
		t.Fatalf("вывод гейта c1 должен содержать ответ git: %q", res[0].GateOutput)
	}
	if res[0].Turns != 7 || string(res[0].RawOutput) != "{}" || res[0].Index != 1 {
		t.Fatalf("данные о работе исполнителя потеряны: %+v", res[0])
	}
}

func TestSwarmStaleIndexLockKeepsCandidate(t *testing.T) {
	res := dfSwarm(t, "stale-lock", func(dir string) error {
		out, err := exec.Command("git", "-C", dir, "rev-parse", "--absolute-git-dir").Output()
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(strings.TrimSpace(string(out)), "index.lock"), nil, 0o644)
	})
	if res[0].DQ != "" || !res[0].GatePassed {
		t.Fatalf("c1 должен быть зелёным: %+v", res[0])
	}
	if !strings.Contains(res[0].Patch, "return a + b") || !slices.Equal(res[0].SourceFiles, []string{"calc.go"}) {
		t.Fatalf("патч c1 (%v):\n%s", res[0].SourceFiles, res[0].Patch)
	}
}

func TestSwarmFrozenTestReplacedByDirectory(t *testing.T) {
	res := dfSwarm(t, "frozen-dir", func(dir string) error {
		path := filepath.Join(dir, "calc_test.go")
		if err := os.Remove(path); err != nil {
			return err
		}
		return os.Mkdir(path, 0o755)
	})
	if res[0].DQ != gate.DQTestTampered || !slices.Equal(res[0].TamperedFiles, []string{"calc_test.go"}) {
		t.Fatalf("c1 должен получить DQ_TEST_TAMPERED: %+v", res[0])
	}
}
