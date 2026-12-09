package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
	"github.com/openfibe/openfibe/internal/core/run"
)

// Тесты change bench-stop-on-stand-unavailable: код выхода и сообщение fibe bench.

// bstRunner отвечает ошибкой недоступного стенда на задаче failID.
type bstRunner struct {
	failID string
	calls  []string
	ok     bcliRunner
}

func (r *bstRunner) RunTask(ctx context.Context, spec run.RunSpec) (*run.RunReport, error) {
	r.calls = append(r.calls, spec.TaskID)
	if spec.TaskID == r.failID {
		return nil, fmt.Errorf("%w: model server http://127.0.0.1:8004 is unavailable: connection refused", run.ErrStandUnavailable)
	}
	return r.ok.RunTask(ctx, spec)
}

// Сценарий «Код выхода и сообщение».
func TestBenchCmdStandUnavailableExit1(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1", "t2", "t3")
	r := &bstRunner{failID: "t2", ok: bcliRunner{green: 2}}
	out := filepath.Join(t.TempDir(), "b")
	code, stdout, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", out)
	if code != 1 {
		t.Fatalf("недоступный стенд: код %d\n%s\n%s", code, stdout, stderr)
	}
	if strings.Join(r.calls, ",") != "t1,t2" {
		t.Fatalf("после остановки задачи не запускаются: %v", r.calls)
	}
	if !strings.Contains(stderr, "fibe bench: model server unavailable: stopped at task t2 (2 of 3); rerun with --only t2,t3\n") {
		t.Fatalf("нет сообщения об остановке: %q", stderr)
	}
	if stdout != "" {
		t.Fatalf("сводка при остановке не печатается: %q", stdout)
	}
	saved, err := bench.ReadResult(filepath.Join(out, bench.ResultFile))
	if err != nil || !saved.StandUnavailable || len(saved.Tasks) != 2 {
		t.Fatalf("bench.json: %+v, %v", saved, err)
	}
}

// Сценарий «Сводка и сравнение при остановке»: с эталоном и --json stdout пуст, сравнения нет.
func TestBenchCmdStandUnavailableNoSummaryNoComparison(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1", "t2", "t3")
	bl := bcliBaseline(t, run.SliderBalanced, 2)
	r := &bstRunner{failID: "t2", ok: bcliRunner{green: 2}}
	out := filepath.Join(t.TempDir(), "b")
	code, stdout, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", out, "--baseline", bl, "--json")
	if code != 1 || stdout != "" {
		t.Fatalf("код %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	saved, err := bench.ReadResult(filepath.Join(out, bench.ResultFile))
	if err != nil || !saved.StandUnavailable || saved.Comparison != nil {
		t.Fatalf("bench.json: %+v, %v", saved, err)
	}
}

// Сценарий «Стенд пропал на последней задаче».
func TestBenchCmdStandUnavailableOnLastTask(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1", "t2")
	r := &bstRunner{failID: "t2", ok: bcliRunner{green: 2}}
	code, stdout, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"))
	if code != 1 || stdout != "" {
		t.Fatalf("код %d, stdout %q", code, stdout)
	}
	if !strings.Contains(stderr, "stopped at task t2 (2 of 2); rerun with --only t2\n") {
		t.Fatalf("нет сообщения об остановке: %q", stderr)
	}
}

// Стенд пропал на первой же задаче: сообщение называет её и весь набор.
func TestBenchCmdStandUnavailableOnFirstTask(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1", "t2")
	r := &bstRunner{failID: "t1"}
	code, stdout, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"))
	if code != 1 || stdout != "" {
		t.Fatalf("код %d, stdout %q", code, stdout)
	}
	if !strings.Contains(stderr, "stopped at task t1 (1 of 2); rerun with --only t1,t2\n") {
		t.Fatalf("нет сообщения об остановке: %q", stderr)
	}
}
