package swarm

import (
	"context"
	"errors"
	"github.com/openfibe/openfibe/internal/core/executor"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

func TestRecheckSerialCancellation(t *testing.T) {
	repo, base, manifest := initSwarmRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ws, err := repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: "replay", Name: "original", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Cleanup(context.Background())
	if err := os.Remove(filepath.Join(ws.Path, "calc.go")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Path, "new.bin"), []byte{0, 1, 2, 3}, 0644); err != nil {
		t.Fatal(err)
	}
	diff, err := ws.Diff(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tc, _ := toolchain.Builtin("go")
	tc.Serial = true
	c := CandidateResult{Index: 1, Patch: diff.Patch, GateOutput: "before", InputTokens: 40}
	d := c
	d.Index = 2
	d.Lane = config.LanePaid
	dq := c
	dq.Index = 3
	dq.DQ = gate.DQTestTampered
	q := &executor.Queue{}
	ctx = executor.WithProjectQueue(ctx, q)
	release, err := q.Acquire(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var states []bool
	var done []int
	opts := BestOfNOptions{TaskID: "replay", FrozenBase: base, Manifest: manifest, Toolchain: &tc, OptimalJobs: 3, GateTimeout: time.Minute, GateCmd: "test ! -f calc.go && test -s new.bin", OnCandidateGate: func(i int, _ Lens, waiting bool) {
		if i == 1 {
			states = append(states, waiting)
			if waiting {
				release()
			}
		}
		if i == 2 {
			cancel()
		}
	}, OnCandidateDone: func(v CandidateResult) { done = append(done, v.Index) }}
	out, err := NewRunner(repo, nil).Recheck(ctx, opts, []CandidateResult{c, d, dq})
	if !slices.Equal(states, []bool{true, false}) {
		t.Fatal(states)
	}
	if err == nil || len(done) != 1 || done[0] != 1 || !out[0].GatePassed || out[0].InputTokens != 40 || out[1].GateInterrupted || out[1].GateOutput != "before" || out[2].DQ != dq.DQ {
		t.Fatalf("%+v %v %v", out, err, done)
	}
}

type diagnosticEnv struct {
	sandbox.Host
	run func(context.Context, string, []string) (proc.Result, error)
}

func (e diagnosticEnv) Run(ctx context.Context, _ string, name string, args ...string) (proc.Result, error) {
	return e.run(ctx, name, args)
}

func TestCompileTestsIsolation(t *testing.T) {
	repo, base, manifest := initSwarmRepo(t)
	tc, _ := toolchain.Builtin("go")
	tc.Serial = true
	tc.Dir = "sub"
	const patch = "diff --git a/new.go b/new.go\nnew file mode 100644\n--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+package demo\n"
	candidates := []CandidateResult{{Index: 1, Patch: patch, GateOutput: "old"}, {Index: 2, Patch: patch}, {Index: 3, Patch: patch, DQ: gate.DQTestTampered}}
	opts := BestOfNOptions{TaskID: "compile", FrozenBase: base, Manifest: manifest, Toolchain: &tc, OptimalJobs: 3, GateTimeout: 20 * time.Millisecond}
	var calls atomic.Int32
	opts.Sandbox = diagnosticEnv{run: func(ctx context.Context, name string, args []string) (proc.Result, error) {
		if name != "go" || !slices.Equal(args, []string{"-C", "sub", "test", "-c", "-gcflags=-e", "-o", "/dev/null", "./pkg"}) {
			t.Error(name, args)
		}
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return proc.Result{Stderr: []byte("incomplete"), TimedOut: true}, ctx.Err()
		}
		return proc.Result{ExitCode: 1, Stderr: []byte("complete")}, nil
	}}
	runner := NewRunner(repo, nil)
	logs, err := runner.CompileTests(context.Background(), opts, candidates, []string{"./pkg"})
	if err != nil || calls.Load() != 2 || logs[0] != "" || logs[1] != "\ncomplete" || logs[2] != "" || candidates[0].GateOutput != "old" {
		t.Fatal(err, logs, calls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts.Sandbox = diagnosticEnv{run: func(ctx context.Context, _ string, _ []string) (proc.Result, error) {
		calls.Add(1)
		cancel()
		return proc.Result{}, ctx.Err()
	}}
	_, err = runner.CompileTests(ctx, opts, candidates, []string{"./pkg"})
	if !errors.Is(err, context.Canceled) || calls.Load() != 3 {
		t.Fatal(err, calls.Load())
	}
}
