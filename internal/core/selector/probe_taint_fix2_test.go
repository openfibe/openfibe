package selector

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-sandbox, правки по ревью 334a16e: заражение в ячейке зонда — fail этой
// и всех следующих ячеек кандидата, без записи файла и без гейта (design §13).

type ptaintEnv struct {
	mu    sync.Mutex
	calls map[string]int // вызовы по суффиксу рабочей копии
}

func (e *ptaintEnv) Run(_ context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.calls == nil {
		e.calls = map[string]int{}
	}
	if strings.HasSuffix(dir, "probe-eval-c1") {
		e.calls["c1"]++
		return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")},
			errors.Join(errors.New("exit status 1"), fmt.Errorf("%w: sub/.git", sandbox.ErrTainted))
	}
	e.calls["other"]++
	return proc.Result{Stdout: []byte("ok\n")}, nil
}

func (e *ptaintEnv) Check(context.Context) error { return nil }
func (e *ptaintEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func TestProbeCellTaintFailsAllLaterCellsOfCandidate(t *testing.T) {
	repo, base := initProbeRepo(t)
	first, second := "a/fibe_probe_02_test.go", "a/fibe_probe_03_test.go"
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		writeIn(t, req.WorkDir, first, "package a_test\n\nimport \"testing\"\n\nfunc TestProbeTwo(t *testing.T) {}\n")
		writeIn(t, req.WorkDir, second, "package a_test\n\nimport \"testing\"\n\nfunc TestProbeThree(t *testing.T) {}\n")
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	env := &ptaintEnv{}
	pm, err := RunBlindProbes(context.Background(), repo, ex, ProbeOptions{
		TaskID:       "ptaint",
		TaskPrompt:   "Clamp обрезает отрицательные до 0",
		FrozenBase:   base,
		AuthorFamily: "qwen",
		ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups: []UniqueGroup{
			{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: clampPatch}},
			{Label: "B", Representative: swarm.CandidateResult{Index: 2, GatePassed: true, Patch: clampPatch}},
		},
		GateTimeout: 60 * time.Second,
		Sandbox:     env,
	})
	if err != nil {
		t.Fatalf("заражение ячейки не должно ронять шаг зондов: %v", err)
	}
	if pm == nil {
		t.Fatal("матрица зондов пуста")
	}
	for _, rel := range []string{first, second} {
		res := pm.Results[rel]
		if res[1] != "fail" || res[2] != "pass" {
			t.Fatalf("%s: ячейки %v, нужны c1=fail, c2=pass (skipped=%v)", rel, res, pm.SkippedFiles)
		}
	}
	if env.calls["c1"] != 1 {
		t.Fatalf("после заражения гейт в копии c1 больше не запускается: вызовов %d", env.calls["c1"])
	}
	if env.calls["other"] != 2 {
		t.Fatalf("ячейки c2 идут как прежде: вызовов %d", env.calls["other"])
	}
}
