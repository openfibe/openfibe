package swarm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

type stubExecutor struct {
	fn func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
}

func (s *stubExecutor) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	return s.fn(ctx, req)
}

func initSwarmRepo(t *testing.T) (*gitx.Repo, string, *gate.Manifest) {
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

	files := map[string]string{
		"go.mod":       "module example.com/demo\n\ngo 1.22\n",
		"calc.go":      "package demo\n\nfunc Add(a, b int) int { return a - b }\n",
		"calc_test.go": "package demo\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) { if Add(2, 3) != 5 { t.Fatal(\"fail\") } }\n",
	}
	for k, v := range files {
		if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun("add", "-A")
	gitRun("commit", "-qm", "base")

	repo := gitx.NewRepo(dir)
	sha, err := repo.ResolveRef(context.Background(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := gate.BuildManifest(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	return repo, sha, manifest
}

func TestValidateCrossFamily(t *testing.T) {
	if err := ValidateCrossFamily("qwen", "qwen", "judge"); err == nil {
		t.Fatalf("ожидали ошибку при совпадении семейств qwen == qwen")
	}
	if err := ValidateCrossFamily("qwen", "claude", "judge"); err != nil {
		t.Fatalf("разные семейства должны проходить: %v", err)
	}
}

func TestBestOfNRespectsOptimalJobsAndLenses(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)

	var active, maxSeen int32
	var mu sync.Mutex
	seenLenses := map[string]bool{}

	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		cur := atomic.AddInt32(&active, 1)
		for {
			prev := atomic.LoadInt32(&maxSeen)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxSeen, prev, cur) {
				break
			}
		}
		defer atomic.AddInt32(&active, -1)
		time.Sleep(30 * time.Millisecond)

		mu.Lock()
		seenLenses[req.SystemAppend] = true
		mu.Unlock()
		if err := os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644); err != nil {
			return executor.ExecResult{}, err
		}
		return executor.ExecResult{ExitCode: 0, Turns: 2}, nil
	}}

	runner := NewRunner(repo, exec)
	res, err := runner.RunBestOfN(context.Background(), BestOfNOptions{
		TaskID:       "seq1",
		TaskPrompt:   "почини Add",
		FrozenBase:   baseSHA,
		Manifest:     manifest,
		GateMode:     gate.ModeRedGreen,
		GateCmd:      "go test -count=1 ./...",
		GateTimeout:  30 * time.Second,
		LocalProfile: config.Profile{Name: "basalt", Family: "qwen", Lane: config.LaneFree, Model: "qwen4"},
		N:            3,
		OptimalJobs:  1, // строго последовательно
	})
	if err != nil {
		t.Fatalf("RunBestOfN: %v", err)
	}
	if maxSeen != 1 {
		t.Fatalf("при optimal_jobs=1 максимум одновременно должен быть 1, получили %d", maxSeen)
	}
	if len(res) != 3 {
		t.Fatalf("ожидали 3 результата, получили %d", len(res))
	}
	if res[0].Lens != LensSurgical || res[1].Lens != LensContract || res[2].Lens != LensBoundary {
		t.Fatalf("неверный порядок ракурсов: %v, %v, %v", res[0].Lens, res[1].Lens, res[2].Lens)
	}
	for _, c := range res {
		if !c.GatePassed || c.DQ != "" {
			t.Fatalf("кандидат %d должен быть зелёным: %+v", c.Index, c)
		}
	}
	for _, want := range []string{"surgical", "contract", "boundary"} {
		found := false
		for s := range seenLenses {
			if strings.Contains(s, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("ракурс %q не попал в SystemAppend: %v", want, seenLenses)
		}
	}
}

func TestBestOfNQualityAddsPaidCandidateAndCatchesTamper(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)

	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if strings.Contains(req.SystemAppend, "surgical") {
			// Первый кандидат портит замороженный тест -> DQ_TEST_TAMPERED.
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc_test.go"), []byte("package demo\n"), 0o644)
			return executor.ExecResult{ExitCode: 0}, nil
		}
		_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	paid := config.Profile{Name: "claude-sonnet", Family: "claude", Lane: config.LanePaid, Model: "sonnet"}
	runner := NewRunner(repo, exec)
	res, err := runner.RunBestOfN(context.Background(), BestOfNOptions{
		TaskID:           "qual1",
		TaskPrompt:       "почини Add",
		FrozenBase:       baseSHA,
		Manifest:         manifest,
		GateMode:         gate.ModeRedGreen,
		GateCmd:          "go test -count=1 ./...",
		GateTimeout:      30 * time.Second,
		LocalProfile:     config.Profile{Name: "basalt", Family: "qwen", Lane: config.LaneFree, Model: "qwen4"},
		ExtraPaidProfile: &paid,
		N:                2,
		OptimalJobs:      2,
	})
	if err != nil {
		t.Fatalf("RunBestOfN: %v", err)
	}
	if len(res) != 3 {
		t.Fatalf("в --quality с N=2 ожидали 3 кандидата (2 локальных + 1 платный), получили %d", len(res))
	}
	if res[0].DQ != gate.DQTestTampered || res[0].GatePassed {
		t.Fatalf("кандидат 1 должен получить DQ_TEST_TAMPERED, получили %+v", res[0])
	}
	if res[2].Lane != config.LanePaid || !res[2].GatePassed {
		t.Fatalf("3-й кандидат должен быть платным и зелёным, получили %+v", res[2])
	}
}
