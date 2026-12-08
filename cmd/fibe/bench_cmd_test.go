package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/bench"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/stand"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-fibe-bench: команда fibe bench и fibe bench compare (design §9, §10).

func bcliGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func bcliWrite(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const bcliFixedCode = "package p\n\nfunc Add(a, b int) int { return a + b }\n"

// bcliSource — модуль Go: base с ошибкой в Add, commit с тестом и исправлением.
func bcliSource(t *testing.T) (dir, base, commit string) {
	t.Helper()
	dir = t.TempDir()
	bcliGit(t, dir, "init", "-q", "-b", "main")
	bcliGit(t, dir, "config", "user.name", "t")
	bcliGit(t, dir, "config", "user.email", "t@local")
	bcliWrite(t, dir, "go.mod", "module example.com/bcli\n\ngo 1.22\n")
	bcliWrite(t, dir, "p/x.go", "package p\n\nfunc Add(a, b int) int { return a - b }\n")
	bcliGit(t, dir, "add", "-A")
	bcliGit(t, dir, "commit", "-qm", "base")
	base = bcliGit(t, dir, "rev-parse", "HEAD")
	bcliWrite(t, dir, "p/x.go", bcliFixedCode)
	bcliWrite(t, dir, "p/x_test.go", "package p\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Fatal(\"Add\")\n\t}\n}\n")
	bcliGit(t, dir, "add", "-A")
	bcliGit(t, dir, "commit", "-qm", "fix: Add складывает")
	commit = bcliGit(t, dir, "rev-parse", "HEAD")
	return dir, base, commit
}

// bcliTasksFile пишет набор задач с указанными id (все — одна и та же задача источника).
func bcliTasksFile(t *testing.T, base, commit string, ids ...string) string {
	t.Helper()
	var buf bytes.Buffer
	for _, id := range ids {
		line, _ := json.Marshal(map[string]any{
			"id": id, "commit": commit, "base": base, "msg": "fix: Add складывает",
			"tests": []string{"p/x_test.go"}, "srcs": []string{"p/x.go"}, "pkgs": []string{"./p"},
			"red": "test", "failing": []string{"TestAdd"}, "fix_lines": 1,
		})
		buf.Write(line)
		buf.WriteByte('\n')
	}
	p := filepath.Join(t.TempDir(), "tasks.jsonl")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

type bcliRunner struct {
	mu    sync.Mutex
	specs []run.RunSpec
	green int
	err   error
}

func (r *bcliRunner) RunTask(ctx context.Context, spec run.RunSpec) (*run.RunReport, error) {
	r.mu.Lock()
	r.specs = append(r.specs, spec)
	r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	var cands []swarm.CandidateResult
	for i := 0; i < 2; i++ {
		cands = append(cands, swarm.CandidateResult{Index: i + 1, Lane: config.LaneFree, GatePassed: i < r.green, Duration: time.Second})
	}
	return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusReadyForReview, Candidates: cands, WallSeconds: 10, LocalExecutor: "cli"}, nil
}

func bcliCfg() *config.Config {
	return &config.Config{
		DefaultLocal: "basalt",
		DefaultPaid:  "claude-sonnet",
		Profiles: map[string]config.Profile{
			"basalt":        {Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, BaseURL: "http://127.0.0.1:8004"},
			"claude-sonnet": {Name: "claude-sonnet", Kind: config.KindClaudeSub, Family: "claude", Lane: config.LanePaid, Model: "sonnet"},
		},
	}
}

func bcliRun(t *testing.T, deps benchDeps, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cmdBench(args, &out, &errb, deps)
	return code, out.String(), errb.String()
}

func TestBenchCmdRequiresTasks(t *testing.T) {
	r := &bcliRunner{}
	if code, _, _ := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--repo", t.TempDir()); code != 2 {
		t.Fatalf("без --tasks код %d", code)
	}
	if len(r.specs) != 0 {
		t.Fatal("движок не должен вызываться")
	}
}

func TestBenchCmdOnly(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1", "t2", "t3")
	r := &bcliRunner{green: 1}
	out := filepath.Join(t.TempDir(), "b")
	code, _, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", out, "--only", "t2")
	if code != 0 {
		t.Fatalf("код %d: %s", code, stderr)
	}
	if len(r.specs) != 1 || r.specs[0].TaskID != "t2" {
		t.Fatalf("вызовы движка: %+v", r.specs)
	}
	if !strings.Contains(stderr, "t2") {
		t.Fatalf("нет строки задачи в stderr: %q", stderr)
	}
}

func TestBenchCmdOnlyUnknown(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	r := &bcliRunner{}
	code, _, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"), "--only", "zz")
	if code != 2 || !strings.Contains(stderr, "zz") || len(r.specs) != 0 {
		t.Fatalf("код %d, stderr %q, вызовов %d", code, stderr, len(r.specs))
	}
}

func TestBenchCmdUsageErrors(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	for _, extra := range [][]string{
		{"--executor", "gpt"},
		{"--n", "-1"},
		{"--timeout", "-1"},
		{"--gate-timeout", "-1"},
	} {
		r := &bcliRunner{}
		args := append([]string{"--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b")}, extra...)
		if code, _, _ := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, args...); code != 2 || len(r.specs) != 0 {
			t.Fatalf("%v: код %d, вызовов %d", extra, code, len(r.specs))
		}
	}
}

func TestBenchCmdNonEmptyOut(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	out := t.TempDir()
	bcliWrite(t, out, "old.txt", "x")
	r := &bcliRunner{}
	if code, _, _ := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", out); code != 2 || len(r.specs) != 0 {
		t.Fatalf("непустой --out: код %d, вызовов %d", code, len(r.specs))
	}
}

func TestBenchCmdDefaults(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	cwd := t.TempDir()
	t.Chdir(cwd)
	r := &bcliRunner{green: 1}
	code, _, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src)
	if code != 0 {
		t.Fatalf("код %d: %s", code, stderr)
	}
	sp := r.specs[0]
	if sp.Slider != run.SliderBalanced || sp.N != 0 || sp.AgentTimeout != 20*time.Minute || sp.ExecutorOverride != "" {
		t.Fatalf("значения по умолчанию: slider %q, n %d, timeout %v, executor %q", sp.Slider, sp.N, sp.AgentTimeout, sp.ExecutorOverride)
	}
	matches, _ := filepath.Glob(filepath.Join(cwd, ".fibe", "bench", "profile-*", bench.ResultFile))
	if len(matches) != 1 {
		t.Fatalf("bench.json в .fibe/bench/profile-*: %v", matches)
	}
}

func TestBenchCmdExecutorFlag(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	r := &bcliRunner{green: 1}
	code, _, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"), "--executor", "native", "--cheap", "--n", "2", "--timeout", "3")
	if code != 0 {
		t.Fatalf("код %d: %s", code, stderr)
	}
	sp := r.specs[0]
	if sp.ExecutorOverride != "native" || sp.Slider != run.SliderCheap || sp.N != 2 || sp.AgentTimeout != 3*time.Minute {
		t.Fatalf("флаги не дошли до RunSpec: %+v", sp)
	}
}

func bcliBaseline(t *testing.T, slider run.Slider, green int) string {
	t.Helper()
	trs := []bench.TaskResult{{ID: "t1", Status: "READY_FOR_REVIEW", Candidates: 2, Green: green, WallSec: 10, CandidateSec: []float64{1, 1}}}
	res := &bench.Result{Executor: "cli", Slider: slider, Tasks: trs, Summary: bench.Summarize(trs)}
	p := filepath.Join(t.TempDir(), "baseline.json")
	if err := bench.WriteResult(p, res); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBenchCmdBaselineRegressionExit4(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	bl := bcliBaseline(t, run.SliderBalanced, 2)
	r := &bcliRunner{green: 1}
	out := filepath.Join(t.TempDir(), "b")
	code, stdout, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", out, "--baseline", bl)
	if code != 4 {
		t.Fatalf("просадка: код %d\n%s\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "pass_at_1") {
		t.Fatalf("нет таблицы проверок: %q", stdout)
	}
	saved, err := bench.ReadResult(filepath.Join(out, bench.ResultFile))
	if err != nil || saved.Comparison == nil || saved.Comparison.OK {
		t.Fatalf("сравнение в bench.json: %+v, %v", saved, err)
	}
}

func TestBenchCmdBaselineOKJSON(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	bl := bcliBaseline(t, run.SliderBalanced, 1)
	r := &bcliRunner{green: 1}
	code, stdout, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"), "--baseline", bl, "--json")
	if code != 0 {
		t.Fatalf("без просадки: код %d: %s", code, stderr)
	}
	var res bench.Result
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("--json не bench.json: %v\n%s", err, stdout)
	}
	if res.Comparison == nil || !res.Comparison.OK || len(res.Tasks) != 1 {
		t.Fatalf("--json: %+v", res)
	}
}

func TestBenchCmdBaselineMissing(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	missing := filepath.Join(t.TempDir(), "missing.json")
	r := &bcliRunner{}
	code, _, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"), "--baseline", missing)
	if code != 1 || !strings.Contains(stderr, "missing.json") || len(r.specs) != 0 {
		t.Fatalf("код %d, stderr %q, вызовов %d", code, stderr, len(r.specs))
	}
}

func TestBenchCmdBaselineOtherSlider(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	bl := bcliBaseline(t, run.SliderBalanced, 1)
	r := &bcliRunner{}
	code, _, _ := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"), "--cheap", "--baseline", bl)
	if code != 1 || len(r.specs) != 0 {
		t.Fatalf("эталон с другим ползунком: код %d, вызовов %d", code, len(r.specs))
	}
}

func TestBenchCmdTaskErrorKeepsExit0(t *testing.T) {
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "t1")
	r := &bcliRunner{err: errors.New("RED не подтвердился")}
	code, _, stderr := bcliRun(t, benchDeps{Runner: r, Config: bcliCfg()}, "--tasks", tasks, "--repo", src, "--out", filepath.Join(t.TempDir(), "b"))
	if code != 0 {
		t.Fatalf("ошибка задачи не меняет код: %d", code)
	}
	if !strings.Contains(stderr, "RED не подтвердился") {
		t.Fatalf("нет ошибки задачи в stderr: %q", stderr)
	}
}

func TestBenchCompareSubcommand(t *testing.T) {
	a := bcliBaseline(t, run.SliderBalanced, 2)
	b := bcliBaseline(t, run.SliderBalanced, 1)
	code, stdout, _ := bcliRun(t, benchDeps{}, "compare", a, b)
	if code != 4 || !strings.Contains(stdout, "pass_at_1") {
		t.Fatalf("compare с просадкой: код %d\n%s", code, stdout)
	}
	if code, _, _ := bcliRun(t, benchDeps{}, "compare", a, a); code != 0 {
		t.Fatalf("compare одинаковых: код %d", code)
	}
}

func TestBenchCompareBrokenFile(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "a.json")
	bcliWrite(t, dir, "a.json", "{не json")
	good := bcliBaseline(t, run.SliderBalanced, 1)
	code, _, stderr := bcliRun(t, benchDeps{}, "compare", bad, good)
	if code != 1 || !strings.Contains(stderr, "a.json") {
		t.Fatalf("битый файл: код %d, stderr %q", code, stderr)
	}
}

type bcliExec struct{}

func (bcliExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	if req.Profile.Lane == config.LaneFree {
		_ = os.WriteFile(filepath.Join(req.WorkDir, "p", "x.go"), []byte(bcliFixedCode), 0o644)
	}
	return executor.ExecResult{ExitCode: 0}, nil
}

type bcliProber struct{}

func (bcliProber) Probe(ctx context.Context, p config.Profile) (*stand.ProbeResult, error) {
	return &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 1, Known: true}, nil
}

func TestBenchCmdRealEngineNoJournal(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("нет go в PATH")
	}
	src, base, commit := bcliSource(t)
	tasks := bcliTasksFile(t, base, commit, "e2e1")
	journal := filepath.Join(t.TempDir(), "journal.db")
	t.Setenv("FIBE_JOURNAL", journal)
	out := filepath.Join(t.TempDir(), "b")
	code, stdout, stderr := bcliRun(t, benchDeps{Exec: bcliExec{}, Prober: bcliProber{}, Config: bcliCfg()},
		"--tasks", tasks, "--repo", src, "--out", out, "--cheap", "--n", "1", "--gate-timeout", "2")
	if code != 0 {
		t.Fatalf("код %d\n%s\n%s", code, stdout, stderr)
	}
	if _, err := os.Stat(journal); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("бенч создал журнал: %v", err)
	}
	res, err := bench.ReadResult(filepath.Join(out, bench.ResultFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tasks) != 1 || res.Tasks[0].Error != "" || res.Tasks[0].Green != 1 {
		t.Fatalf("задача на настоящем движке: %+v", res.Tasks)
	}
	if n := bcliGit(t, src, "rev-list", "--all", "--count"); n != "2" {
		t.Fatalf("исходный репозиторий изменён: %s коммитов", n)
	}
}
