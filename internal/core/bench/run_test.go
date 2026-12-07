package bench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-fibe-bench: прогон набора (design §4, §7).

func brunGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// brunSource — исходный репозиторий: base (p/x.go) → commit (p/x.go, p/x_test.go).
func brunSource(t *testing.T) (dir, base, commit string) {
	t.Helper()
	dir = t.TempDir()
	brunGit(t, dir, "init", "-q", "-b", "main")
	brunGit(t, dir, "config", "user.name", "t")
	brunGit(t, dir, "config", "user.email", "t@local")
	_ = os.MkdirAll(filepath.Join(dir, "p"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "p/x.go"), []byte("package p\n"), 0o644)
	brunGit(t, dir, "add", "-A")
	brunGit(t, dir, "commit", "-qm", "base")
	base = brunGit(t, dir, "rev-parse", "HEAD")
	_ = os.WriteFile(filepath.Join(dir, "p/x.go"), []byte("package p\n// fix\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "p/x_test.go"), []byte("package p\n"), 0o644)
	brunGit(t, dir, "add", "-A")
	brunGit(t, dir, "commit", "-qm", "fix")
	commit = brunGit(t, dir, "rev-parse", "HEAD")
	return dir, base, commit
}

func brunTasks(base, commit string, ids ...string) []Task {
	var out []Task
	for _, id := range ids {
		out = append(out, Task{ID: id, Commit: commit, Base: base, Msg: "fix: " + id,
			Tests: []string{"p/x_test.go"}, Pkgs: []string{"./p"}, Red: "test", Failing: []string{"TestX"}})
	}
	return out
}

type brunStub struct {
	specs []run.RunSpec
	fn    func(ctx context.Context, spec run.RunSpec) (*run.RunReport, error)
}

func (s *brunStub) RunTask(ctx context.Context, spec run.RunSpec) (*run.RunReport, error) {
	s.specs = append(s.specs, spec)
	if s.fn != nil {
		return s.fn(ctx, spec)
	}
	return brunGreenReport(spec), nil
}

func brunGreenReport(spec run.RunSpec) *run.RunReport {
	return &run.RunReport{
		TaskID:        spec.TaskID,
		Status:        run.StatusReadyForReview,
		RunDir:        filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID),
		LocalExecutor: "cli",
		Candidates: []swarm.CandidateResult{
			{Index: 1, Lane: config.LaneFree, GatePassed: true, Duration: 5 * time.Second},
		},
		WallSeconds: 7,
	}
}

func brunOpts(t *testing.T, src string) Options {
	return Options{
		TasksPath:    "tasks.jsonl",
		SrcRepo:      src,
		OutDir:       filepath.Join(t.TempDir(), "bench"),
		Executor:     config.ExecutorNative,
		Slider:       run.SliderBalanced,
		N:            3,
		AgentTimeout: 7 * time.Minute,
		GateTimeout:  2 * time.Minute,
		Config:       &config.Config{DefaultLocal: "basalt"},
	}
}

func TestBenchRunPassesRunSpec(t *testing.T) {
	src, base, commit := brunSource(t)
	opts := brunOpts(t, src)
	stub := &brunStub{}
	res, err := Run(context.Background(), stub, brunTasks(base, commit, "a1b2c3d4"), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(stub.specs) != 1 {
		t.Fatalf("вызовов движка: %d", len(stub.specs))
	}
	sp := stub.specs[0]
	tk := brunTasks(base, commit, "a1b2c3d4")[0]
	if sp.TaskID != "a1b2c3d4" || sp.Class != "bugfix" || sp.GateMode != gate.ModeRedGreen || sp.BaseRef != "HEAD" {
		t.Fatalf("RunSpec: %+v", sp)
	}
	if len(sp.FrozenTests) != 1 || sp.FrozenTests[0] != "p/x_test.go" {
		t.Fatalf("FrozenTests: %v", sp.FrozenTests)
	}
	if !sp.IsolatedSnapshot || sp.ExecutorOverride != config.ExecutorNative || !sp.ForceProbes || sp.SkillRoots != nil {
		t.Fatalf("изоляция, исполнитель, зонды, скиллы: %+v", sp)
	}
	if sp.KeepProbes == nil || *sp.KeepProbes {
		t.Fatalf("KeepProbes должен быть false: %v", sp.KeepProbes)
	}
	if sp.Slider != run.SliderBalanced || sp.N != 3 || sp.AgentTimeout != 7*time.Minute || sp.GateTimeout != 2*time.Minute || sp.Config != opts.Config {
		t.Fatalf("ползунок, N, сроки, конфиг: %+v", sp)
	}
	if sp.GateCmd != GateCmd(tk) || sp.TaskPrompt != Prompt(tk) {
		t.Fatalf("гейт или текст задачи: %q", sp.GateCmd)
	}
	rel, err := filepath.Rel(opts.OutDir, sp.RepoRoot)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("RepoRoot %s вне каталога бенча %s", sp.RepoRoot, opts.OutDir)
	}
	if n := brunGit(t, sp.RepoRoot, "rev-list", "--all", "--count"); n != "1" {
		t.Fatalf("снимок задачи с историей: %s коммитов", n)
	}
	if data, _ := os.ReadFile(filepath.Join(sp.RepoRoot, "p/x_test.go")); string(data) != "package p\n" {
		t.Fatalf("тест не из commit: %q", data)
	}
	if res.Executor != config.ExecutorNative || res.Slider != run.SliderBalanced || res.N != 3 || res.SrcRepo != src || res.TasksPath != "tasks.jsonl" {
		t.Fatalf("шапка результата: %+v", res)
	}
	if len(res.Tasks) != 1 || res.Tasks[0].Green != 1 || res.Interrupted {
		t.Fatalf("задачи результата: %+v", res.Tasks)
	}
}

func TestBenchRunCheapNoForcedProbes(t *testing.T) {
	src, base, commit := brunSource(t)
	opts := brunOpts(t, src)
	opts.Slider = run.SliderCheap
	stub := &brunStub{}
	if _, err := Run(context.Background(), stub, brunTasks(base, commit, "t1"), opts); err != nil {
		t.Fatal(err)
	}
	if stub.specs[0].ForceProbes {
		t.Fatal("при cheap зонды не форсируются")
	}
}

func TestBenchRunOrderAndErrorContinues(t *testing.T) {
	src, base, commit := brunSource(t)
	stub := &brunStub{fn: func(ctx context.Context, spec run.RunSpec) (*run.RunReport, error) {
		if spec.TaskID == "t2" {
			return nil, errors.New("RED не подтвердился")
		}
		return brunGreenReport(spec), nil
	}}
	res, err := Run(context.Background(), stub, brunTasks(base, commit, "t1", "t2", "t3"), brunOpts(t, src))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var order []string
	for _, s := range stub.specs {
		order = append(order, s.TaskID)
	}
	if strings.Join(order, ",") != "t1,t2,t3" {
		t.Fatalf("порядок: %v", order)
	}
	if len(res.Tasks) != 3 || !strings.Contains(res.Tasks[1].Error, "RED не подтвердился") || res.Tasks[2].Error != "" {
		t.Fatalf("результаты: %+v", res.Tasks)
	}
	if res.Summary.Errors != 1 || res.Summary.Tasks != 2 {
		t.Fatalf("сводка: %+v", res.Summary)
	}
}

func TestBenchRunSnapshotErrorContinues(t *testing.T) {
	src, base, commit := brunSource(t)
	tasks := brunTasks(base, commit, "t1", "t2")
	tasks[0].Base = "0123456789abcdef0123456789abcdef01234567"
	stub := &brunStub{}
	res, err := Run(context.Background(), stub, tasks, brunOpts(t, src))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(stub.specs) != 1 || stub.specs[0].TaskID != "t2" {
		t.Fatalf("движок для задачи без снимка не вызывается: %d вызовов", len(stub.specs))
	}
	if !strings.Contains(res.Tasks[0].Error, tasks[0].Base) {
		t.Fatalf("ошибка снимка не называет коммит: %q", res.Tasks[0].Error)
	}
}

func TestBenchRunInterrupt(t *testing.T) {
	src, base, commit := brunSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := &brunStub{fn: func(c context.Context, spec run.RunSpec) (*run.RunReport, error) {
		if spec.TaskID == "t2" {
			cancel()
			rep := brunGreenReport(spec)
			rep.Status = run.StatusInterrupted
			return rep, fmt.Errorf("прогон прерван: %w", c.Err())
		}
		return brunGreenReport(spec), nil
	}}
	opts := brunOpts(t, src)
	res, err := Run(ctx, stub, brunTasks(base, commit, "t1", "t2", "t3"), opts)
	if err != nil {
		t.Fatalf("прерывание — не ошибка бенча: %v", err)
	}
	if len(stub.specs) != 2 {
		t.Fatalf("после прерывания задачи не запускаются: %d вызовов", len(stub.specs))
	}
	if !res.Interrupted || len(res.Tasks) != 2 || res.Tasks[1].Status != string(run.StatusInterrupted) {
		t.Fatalf("результат прерывания: %+v", res)
	}
	saved, err := ReadResult(filepath.Join(opts.OutDir, ResultFile))
	if err != nil {
		t.Fatalf("ReadResult: %v", err)
	}
	if !saved.Interrupted || len(saved.Tasks) != 2 {
		t.Fatalf("bench.json после прерывания: %+v", saved)
	}
}

func TestBenchRunSavesAfterEachTask(t *testing.T) {
	src, base, commit := brunSource(t)
	opts := brunOpts(t, src)
	var midTasks = -1
	stub := &brunStub{fn: func(ctx context.Context, spec run.RunSpec) (*run.RunReport, error) {
		if spec.TaskID == "t2" {
			saved, err := ReadResult(filepath.Join(opts.OutDir, ResultFile))
			if err != nil {
				t.Errorf("bench.json во время второй задачи: %v", err)
			} else {
				midTasks = len(saved.Tasks)
			}
		}
		return brunGreenReport(spec), nil
	}}
	if _, err := Run(context.Background(), stub, brunTasks(base, commit, "t1", "t2"), opts); err != nil {
		t.Fatal(err)
	}
	if midTasks != 1 {
		t.Fatalf("во время второй задачи в bench.json задач: %d", midTasks)
	}
	final, err := ReadResult(filepath.Join(opts.OutDir, ResultFile))
	if err != nil || len(final.Tasks) != 2 || final.Summary.Tasks != 2 {
		t.Fatalf("итоговый bench.json: %+v, %v", final, err)
	}
}

func TestBenchRunRejectsNonEmptyOutDir(t *testing.T) {
	src, base, commit := brunSource(t)
	opts := brunOpts(t, src)
	_ = os.MkdirAll(opts.OutDir, 0o755)
	_ = os.WriteFile(filepath.Join(opts.OutDir, "old.txt"), []byte("x"), 0o644)
	stub := &brunStub{}
	if _, err := Run(context.Background(), stub, brunTasks(base, commit, "t1"), opts); err == nil {
		t.Fatal("непустой каталог бенча должен отвергаться")
	}
	if len(stub.specs) != 0 {
		t.Fatal("движок не должен вызываться")
	}
}

func TestBenchRunExecutorFromReport(t *testing.T) {
	src, base, commit := brunSource(t)
	opts := brunOpts(t, src)
	opts.Executor = ""
	res, err := Run(context.Background(), &brunStub{}, brunTasks(base, commit, "t1"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.Executor != "cli" {
		t.Fatalf("исполнитель из отчёта: %q", res.Executor)
	}
}
