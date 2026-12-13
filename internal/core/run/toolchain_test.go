package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/planner"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/stand"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// Тесты change'а swarm-any-language: набор инструментов в прогоне.

// tcrRepo — репозиторий с закоммиченными files (ветка main).
func tcrRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@local")
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-qm", "initial")
	return dir
}

func tcrWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func tcrConfig(tc *config.ToolchainConfig) *config.Config {
	cfg := testConfig()
	cfg.Toolchain = tc
	return cfg
}

func tcrProber() *stubProber {
	return &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 3, Known: true}}
}

func tcrNoWorktrees(t *testing.T, repo string) {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(repo, ".fibe", "wt"))
	if len(entries) != 0 {
		t.Fatalf("working copies were created: %v", entries)
	}
}

// Набор custom на sh: setup один раз за прогон, зависимости у каждого
// кандидата свои, гейт — check набора, Hash Lock — по шаблонам набора.
func TestRunToolchainSetupAndDeps(t *testing.T) {
	count := filepath.Join(t.TempDir(), "setup-count")
	repo := tcrRepo(t, map[string]string{
		".gitignore": "deps/\n",
		"src/v.txt":  "bad\n",
	})
	// Замороженный тест человека: красный на базе.
	tcrWrite(t, filepath.Join(repo, "t", "check.sh"),
		"test -f deps/lib.txt || { echo no deps; exit 3; }\ntest \"$(cat src/v.txt)\" = ok\n")

	var mu sync.Mutex
	saw := map[string]bool{}
	deleted := make(chan struct{})
	exe := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Mode == executor.ModeReadOnly {
			return executor.ExecResult{}, errors.New("no read-only calls expected")
		}
		name := filepath.Base(req.WorkDir)
		lib := filepath.Join(req.WorkDir, "deps", "lib.txt")
		if strings.HasSuffix(name, "-c1") {
			_, err := os.Stat(lib)
			mu.Lock()
			saw[name] = err == nil
			mu.Unlock()
			_ = os.Remove(lib)
			close(deleted)
		} else {
			select {
			case <-deleted:
			case <-time.After(20 * time.Second):
			}
			_, err := os.Stat(lib)
			mu.Lock()
			saw[name] = err == nil
			mu.Unlock()
		}
		_ = os.WriteFile(filepath.Join(req.WorkDir, "src", "v.txt"), []byte("ok\n"), 0o644)
		return executor.ExecResult{Turns: 1}, nil
	}}

	rep, err := NewEngine(exe, tcrProber()).RunTask(context.Background(), RunSpec{
		TaskID:      "tc-deps",
		RepoRoot:    repo,
		TaskPrompt:  "make v ok",
		FrozenTests: []string{"t/check.sh"},
		Slider:      SliderCheap,
		N:           2,
		GateTimeout: 30 * time.Second,
		Config: tcrConfig(&config.ToolchainConfig{
			Name:  "custom",
			Check: "sh t/check.sh",
			Tests: []string{"t/**"},
			Setup: "mkdir -p deps && echo lib > deps/lib.txt && echo run >> " + count,
			Deps:  []string{"deps"},
		}),
	})
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.GateCmd != "sh t/check.sh" || rep.Toolchain != "custom (config)" {
		t.Fatalf("gate %q, toolchain %q", rep.GateCmd, rep.Toolchain)
	}
	if data, _ := os.ReadFile(count); strings.Count(string(data), "run") != 1 {
		t.Fatalf("setup ran %q", data)
	}
	if len(saw) != 2 {
		t.Fatalf("candidates: %v", saw)
	}
	for name, ok := range saw {
		if !ok {
			t.Fatalf("%s had no dependencies (another candidate's deletion leaked?): %v", name, saw)
		}
	}
	// c1 удалил зависимость — его гейт красный, c2 зелёный.
	var green []int
	for _, c := range rep.Candidates {
		if c.GatePassed {
			green = append(green, c.Index)
		}
	}
	if len(green) != 1 || green[0] != 2 || rep.Status != StatusReadyForReviewUnjudged {
		t.Fatalf("green %v, status %s, err %s", green, rep.Status, rep.Error)
	}
	out, _ := exec.Command("git", "-C", repo, "diff", "--name-only", "main", "fibe/tc-deps").CombinedOutput()
	if strings.Contains(string(out), "deps/") || !strings.Contains(string(out), "src/v.txt") {
		t.Fatalf("branch diff: %s", out)
	}
	// Копия базы убрана вместе с прогоном.
	tcrNoWorktrees(t, repo)
}

// Сбой setup кончает прогон до кандидатов с концом вывода в причине.
func TestRunToolchainSetupFails(t *testing.T) {
	repo := tcrRepo(t, map[string]string{".gitignore": "deps/\n", "a.txt": "a\n"})
	tcrWrite(t, filepath.Join(repo, "t", "check.sh"), "exit 1\n")
	called := false
	exe := &stubExecutor{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
		called = true
		return executor.ExecResult{}, nil
	}}
	big := strings.Repeat("x", 5000)
	_, err := NewEngine(exe, tcrProber()).RunTask(context.Background(), RunSpec{
		TaskID: "tc-setup-fail", RepoRoot: repo, TaskPrompt: "p", FrozenTests: []string{"t/check.sh"},
		Slider: SliderCheap, N: 2, GateTimeout: 30 * time.Second,
		Config: tcrConfig(&config.ToolchainConfig{Name: "custom", Check: "sh t/check.sh", Tests: []string{"t/**"},
			Setup: "echo " + big + "; echo THE-END; exit 7", Deps: []string{"deps"}}),
	})
	if err == nil || !strings.Contains(err.Error(), "setup") || !strings.Contains(err.Error(), "THE-END") ||
		!strings.Contains(err.Error(), "exit code 7") || strings.Count(err.Error(), "x") > setupTail+100 {
		t.Fatalf("err = %.300v", err)
	}
	if called {
		t.Fatal("executor was called")
	}
	tcrNoWorktrees(t, repo)
}

// Каталог зависимостей не скрыт .gitignore — отказ до кандидатов.
func TestRunToolchainDepsNotIgnored(t *testing.T) {
	repo := tcrRepo(t, map[string]string{"package.json": "{}\n", "package-lock.json": "{}\n"})
	tcrWrite(t, filepath.Join(repo, "a.test.js"), "x\n")
	called := false
	exe := &stubExecutor{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
		called = true
		return executor.ExecResult{}, nil
	}}
	_, err := NewEngine(exe, tcrProber()).RunTask(context.Background(), RunSpec{
		TaskID: "tc-noignore", RepoRoot: repo, TaskPrompt: "p", FrozenTests: []string{"a.test.js"},
		Slider: SliderCheap, N: 2, GateTimeout: 30 * time.Second, Config: testConfig(),
	})
	if err == nil || !strings.Contains(err.Error(), "node_modules") || !strings.Contains(err.Error(), ".gitignore") {
		t.Fatalf("err = %v", err)
	}
	if called {
		t.Fatal("executor was called")
	}
	tcrNoWorktrees(t, repo)
}

// Набора нет — ошибка с причиной до рабочих копий; --pkgs у не-Go — тоже.
func TestRunNoToolchainAndPkgs(t *testing.T) {
	exe := &stubExecutor{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
		t.Fatal("executor was called")
		return executor.ExecResult{}, nil
	}}
	repo := tcrRepo(t, map[string]string{"main.c": "int main(){}\n"})
	_, err := NewEngine(exe, tcrProber()).RunTask(context.Background(), RunSpec{
		TaskID: "tc-none", RepoRoot: repo, TaskPrompt: "p", Slider: SliderCheap, Config: testConfig(),
	})
	if !errors.Is(err, ErrNoToolchain) || !strings.Contains(err.Error(), "toolchain") {
		t.Fatalf("err = %v", err)
	}
	tcrNoWorktrees(t, repo)

	repo = tcrRepo(t, map[string]string{"Cargo.toml": "[package]\n"})
	_, err = NewEngine(exe, tcrProber()).RunTask(context.Background(), RunSpec{
		TaskID: "tc-pkgs", RepoRoot: repo, TaskPrompt: "p", Slider: SliderCheap, Config: testConfig(), Pkgs: "./src",
	})
	if err == nil || !strings.Contains(err.Error(), "--pkgs") {
		t.Fatalf("err = %v", err)
	}
	tcrNoWorktrees(t, repo)
}

// Порядок гейта: --gate → --pkgs (только go) → gate_cmd → check набора.
func TestResolveToolchainGateOrder(t *testing.T) {
	node, _ := toolchain.Builtin("node")
	gotool, _ := toolchain.Builtin("go")
	cases := []struct {
		spec RunSpec
		want string
	}{
		{RunSpec{Toolchain: &node}, "npm test"},
		{RunSpec{Toolchain: &node, Config: &config.Config{GateCmd: "make ci"}}, "make ci"},
		{RunSpec{Toolchain: &node, GateCmd: "x", Config: &config.Config{GateCmd: "make ci"}}, "x"},
		{RunSpec{Toolchain: &gotool, Pkgs: "./a", Config: &config.Config{GateCmd: "make ci"}}, "go build ./... && go vet ./a && go test -count=1 ./a"},
		{RunSpec{Toolchain: &gotool}, "go build ./... && go vet ./... && go test -count=1 ./..."},
	}
	for i, c := range cases {
		spec := c.spec
		if err := resolveToolchain(context.Background(), &spec); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
		if spec.GateCmd != c.want {
			t.Fatalf("%d: gate %q, want %q", i, spec.GateCmd, c.want)
		}
	}
	_ = gate.ModeRedGreen
}

func TestTailUTF8(t *testing.T) {
	s := strings.Repeat("я", 10)
	if got := tail(s, 5); got != "яя" {
		t.Fatalf("tail = %q", got)
	}
	if got := tail("abc", 10); got != "abc" {
		t.Fatalf("tail = %q", got)
	}
}

// tcrNetEnv — песочница-заглушка: исполняет на машине и помечает вызовы
// варианта WithNetwork.
type tcrNetEnv struct {
	net bool
	rec *[]string
	mu  *sync.Mutex
}

func (e *tcrNetEnv) Run(ctx context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	*e.rec = append(*e.rec, fmt.Sprintf("net=%v %s", e.net, args[len(args)-1]))
	e.mu.Unlock()
	return sandbox.Host{}.Run(ctx, dir, name, args...)
}
func (e *tcrNetEnv) Check(context.Context) error { return nil }
func (e *tcrNetEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "x"} }
func (e *tcrNetEnv) WithNetwork() sandbox.Env {
	return &tcrNetEnv{net: true, rec: e.rec, mu: e.mu}
}

// Спека project-toolchain «Сеть только у подготовки».
func TestRunToolchainSetupNetworkInSandbox(t *testing.T) {
	repo := tcrRepo(t, map[string]string{".gitignore": "deps/\n", "src/v.txt": "bad\n"})
	tcrWrite(t, filepath.Join(repo, "t", "check.sh"), "test -f deps/lib.txt && test \"$(cat src/v.txt)\" = ok\n")
	var rec []string
	env := &tcrNetEnv{rec: &rec, mu: &sync.Mutex{}}
	exe := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		_ = os.WriteFile(filepath.Join(req.WorkDir, "src", "v.txt"), []byte("ok\n"), 0o644)
		return executor.ExecResult{Turns: 1}, nil
	}}
	rep, err := NewEngine(exe, tcrProber()).RunTask(context.Background(), RunSpec{
		TaskID: "tc-net", RepoRoot: repo, TaskPrompt: "p", FrozenTests: []string{"t/check.sh"},
		Slider: SliderCheap, N: 1, GateTimeout: 30 * time.Second, Sandbox: env,
		Config: tcrConfig(&config.ToolchainConfig{Name: "custom", Check: "sh t/check.sh", Tests: []string{"t/**"},
			Setup: "mkdir -p deps && echo lib > deps/lib.txt", Deps: []string{"deps"}}),
	})
	if err != nil || rep.Status != StatusReadyForReviewUnjudged {
		t.Fatalf("RunTask: %v, %+v", err, rep)
	}
	var setups, gates int
	for _, r := range rec {
		switch {
		case strings.Contains(r, "mkdir -p deps"):
			setups++
			if !strings.HasPrefix(r, "net=true") {
				t.Fatalf("setup without network: %q", r)
			}
		case strings.Contains(r, "sh t/check.sh"):
			gates++
			if !strings.HasPrefix(r, "net=false") {
				t.Fatalf("gate with network: %q", r)
			}
		}
	}
	if setups != 1 || gates < 2 {
		t.Fatalf("calls: %q", rec)
	}
}

// candidate-selection «Зонды в проекте не на Go»: probe_author не запускается,
// судья — без матрицы, причина в probes_unavailable.
func TestRunNoProbesForNonGo(t *testing.T) {
	repo := tcrRepo(t, map[string]string{"src/v.txt": "bad\n"})
	tcrWrite(t, filepath.Join(repo, "t", "check.sh"), "test \"$(cat src/v.txt)\" = ok\n")
	var judges, writes int
	var mu sync.Mutex
	exe := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		mu.Lock()
		defer mu.Unlock()
		if req.Mode == executor.ModeReadOnly {
			judges++
			if strings.Contains(req.Prompt, "probe") && strings.Contains(req.Prompt, "pass/fail") {
				t.Errorf("judge got a probe matrix")
			}
			raw := []byte(`{"verdict":"winner","winner":"A","candidates":[{"id":"A","status":"complete","defects":[]}],"summary":"ok"}`)
			return executor.ExecResult{StructuredOutput: raw}, nil
		}
		writes++
		_ = os.WriteFile(filepath.Join(req.WorkDir, "src", "v.txt"), []byte("ok\n"), 0o644)
		return executor.ExecResult{Turns: 1}, nil
	}}
	rep, err := NewEngine(exe, tcrProber()).RunTask(context.Background(), RunSpec{
		TaskID: "tc-probes", RepoRoot: repo, TaskPrompt: "p", FrozenTests: []string{"t/check.sh"},
		Slider: SliderBalanced, ForceProbes: true, N: 1, GateTimeout: 30 * time.Second,
		Config: tcrConfig(&config.ToolchainConfig{Name: "custom", Check: "sh t/check.sh", Tests: []string{"t/**"}}),
	})
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.ProbesUnavailable != ProbesOnlyGo || rep.Probes != nil || rep.PaidCalls != 1 || judges != 1 || writes != 1 {
		t.Fatalf("probes_unavailable %q, probes %v, paid %d, judges %d, writes %d", rep.ProbesUnavailable, rep.Probes, rep.PaidCalls, judges, writes)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("status %s: %s", rep.Status, rep.Error)
	}
}

// project-toolchain «Планировщик без набора»: ошибка до вызова планировщика;
// fibe do — тоже, и сохранённый план с pkgs у не-go отвергается.
func TestPlanAndDoWithoutToolchain(t *testing.T) {
	exe := &stubExecutor{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
		t.Fatal("planner was called")
		return executor.ExecResult{}, nil
	}}
	repo := tcrRepo(t, map[string]string{"go.mod": "module x\n", "package.json": "{}\n"})
	_, err := NewEngine(exe, tcrProber()).PlanTask(context.Background(), PlanSpec{TaskID: "pl", RepoRoot: repo, Request: "r", Config: testConfig()})
	if !errors.Is(err, ErrNoToolchain) || !strings.Contains(err.Error(), "toolchain: {name: go}") {
		t.Fatalf("plan err = %v", err)
	}
	_, err = NewEngine(exe, tcrProber()).DoTask(context.Background(), DoSpec{PlanSpec: PlanSpec{TaskID: "do", RepoRoot: repo, Request: "r", Config: testConfig()}})
	if !errors.Is(err, ErrNoToolchain) {
		t.Fatalf("do err = %v", err)
	}
	tcrNoWorktrees(t, repo)

	node := tcrRepo(t, map[string]string{"package.json": "{}\n", "src/a.js": "x\n"})
	saved := &planner.Saved{Plan: planner.Plan{Class: "bugfix", Workflow: planner.WorkflowBestOfN, GateMode: "red_green", Pkgs: []string{"./src"}, Task: "t"}}
	_, err = NewEngine(exe, tcrProber()).DoTask(context.Background(), DoSpec{PlanSpec: PlanSpec{TaskID: "do2", RepoRoot: node, Config: testConfig()}, Plan: saved})
	if !errors.Is(err, ErrPlanFailed) || !strings.Contains(err.Error(), "pkgs") {
		t.Fatalf("saved plan err = %v", err)
	}

	// Годный сохранённый план без набора: отказ набора, прогон не начинается.
	both := tcrRepo(t, map[string]string{"go.mod": "module x\n", "package.json": "{}\n", "calc/a.go": "package calc\n"})
	ok := &planner.Saved{Plan: planner.Plan{Class: "bugfix", Workflow: planner.WorkflowBestOfN, GateMode: "red_green", Pkgs: []string{"./calc"}, Task: "t"}}
	_, err = NewEngine(exe, tcrProber()).DoTask(context.Background(), DoSpec{PlanSpec: PlanSpec{TaskID: "do3", RepoRoot: both, Config: testConfig()}, Plan: ok})
	if !errors.Is(err, ErrNoToolchain) || strings.HasPrefix(err.Error(), "fibe do") {
		t.Fatalf("valid saved plan without toolchain: err = %v", err)
	}
	if _, serr := os.Stat(filepath.Join(both, ".fibe", "runs")); serr == nil {
		t.Fatalf("run started without toolchain")
	}
	tcrNoWorktrees(t, both)
}

// stand-profiles «Набор проекта в диагностике» и «Два манифеста в диагностике».
func TestDoctorToolchainCheck(t *testing.T) {
	find := func(rep *DoctorReport, name string) (DoctorCheck, bool) {
		for _, c := range rep.Checks {
			if c.Name == name {
				return c, true
			}
		}
		return DoctorCheck{}, false
	}
	node := tcrRepo(t, map[string]string{"package.json": "{}\n"})
	rep := NewEngine(nil, tcrProber()).DoctorWith(context.Background(), DoctorOptions{RepoRoot: node, Config: testConfig()})
	if c, ok := find(rep, "toolchain"); !ok || !c.OK || c.Details != "node (manifest package.json)" {
		t.Fatalf("toolchain check: %+v", rep.Checks)
	}
	if _, ok := find(rep, "cli:npm"); !ok {
		t.Fatalf("no npm check: %+v", rep.Checks)
	}
	if _, ok := find(rep, "cli:go"); ok {
		t.Fatalf("go is required for node: %+v", rep.Checks)
	}
	two := tcrRepo(t, map[string]string{"go.mod": "module x\n", "package.json": "{}\n"})
	rep = NewEngine(nil, tcrProber()).DoctorWith(context.Background(), DoctorOptions{RepoRoot: two, Config: testConfig()})
	c, ok := find(rep, "toolchain")
	if !ok || c.OK || rep.OK || !strings.Contains(c.Details, "go.mod") || !strings.Contains(c.Details, "package.json") ||
		!strings.Contains(c.Details, "toolchain: {name: go}") {
		t.Fatalf("toolchain check: %+v", c)
	}
}

// fibe doctor вне git-репозитория (CLI передаёт --repo .) не проверяет набор
// и ищет go, как раньше (решение 12).
func TestDoctorOutsideGitSkipsToolchain(t *testing.T) {
	rep := NewEngine(nil, tcrProber()).DoctorWith(context.Background(), DoctorOptions{RepoRoot: t.TempDir(), Config: testConfig()})
	for _, c := range rep.Checks {
		if c.Name == "toolchain" {
			t.Fatalf("toolchain check outside git: %+v", c)
		}
	}
	found := false
	for _, c := range rep.Checks {
		found = found || c.Name == "cli:go"
	}
	if !found {
		t.Fatalf("no go check: %+v", rep.Checks)
	}
}

// stand-profiles «Программа явного набора»: doctor ищет первое слово check.
func TestToolchainProgram(t *testing.T) {
	gotool, _ := toolchain.Builtin("go")
	node, _ := toolchain.Builtin("node")
	cases := []struct {
		tc   *toolchain.Toolchain
		want string
	}{
		{nil, "go"},
		{&gotool, "go"},
		{&node, "npm"},
		{&toolchain.Toolchain{Name: "custom", Check: "make test"}, "make"},
		{&toolchain.Toolchain{Name: "custom", Check: "CI=1 make test"}, "make"},
	}
	for _, c := range cases {
		if got := toolchainProgram(c.tc); got != c.want {
			t.Errorf("toolchainProgram(%+v) = %q, want %q", c.tc, got, c.want)
		}
	}
}
