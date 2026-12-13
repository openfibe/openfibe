package run

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/planner"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// Тесты change'а swarm-subprojects: подпроекты монорепозитория в движке.

const (
	spCalc     = "package calc\n\nfunc Add(a, b int) int { return a - b }\n"
	spCalcOK   = "package calc\n\nfunc Add(a, b int) int { return a + b }\n"
	spCalcTest = "package calc\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 2) != 4 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n"
)

// spRepo — монорепозиторий без манифеста в корне: подпроекты svc/a и svc/b (go),
// в svc/b/calc — дефект и красный тест.
func spRepo(t *testing.T) string {
	t.Helper()
	return tcrRepo(t, map[string]string{
		"README.md":               "mono\n",
		"svc/a/go.mod":            "module a\n\ngo 1.22\n",
		"svc/a/a.go":              "package a\n",
		"svc/b/go.mod":            "module b\n\ngo 1.22\n",
		"svc/b/calc/calc.go":      spCalc,
		"svc/b/calc/calc_test.go": spCalcTest,
	})
}

// spExec — планировщик возвращает plan, кандидат чинит svc/b/calc.
func spExec(t *testing.T, plan string, planned *int, schema *string) *stubExecutor {
	var mu sync.Mutex
	return &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		mu.Lock()
		defer mu.Unlock()
		if req.Mode == executor.ModeReadOnly {
			if strings.Contains(req.JSONSchema, "gate_mode") {
				*planned++
				*schema = req.JSONSchema
				return executor.ExecResult{StructuredOutput: json.RawMessage(plan)}, nil
			}
			t.Errorf("unexpected read-only call")
			return executor.ExecResult{}, errors.New("unexpected")
		}
		_ = os.WriteFile(filepath.Join(req.WorkDir, "svc", "b", "calc", "calc.go"), []byte(spCalcOK), 0o644)
		return executor.ExecResult{Turns: 1}, nil
	}}
}

// Спека autonomous-plan «Задача … в монорепозитории» и «Промпт и схема с подпроектами».
func TestDoSubprojectChosenByPlanner(t *testing.T) {
	repo := spRepo(t)
	planned := 0
	schema := ""
	plan := `{"class":"bugfix","workflow":"best_of_n","gate_mode":"red_green","pkgs":["./calc"],"gate_cmd":"","task":"fix Add in svc/b","rationale":"r","project":"svc/b"}`
	rep, err := NewEngine(spExec(t, plan, &planned, &schema), tcrProber()).DoTask(context.Background(), DoSpec{
		PlanSpec:    PlanSpec{TaskID: "sp-do", RepoRoot: repo, Request: "fix Add", Slider: SliderCheap, Config: testConfig()},
		GateTimeout: 2 * time.Minute,
	})
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if planned != 1 || !strings.Contains(schema, `"project"`) || !strings.Contains(schema, `"svc/a"`) || !strings.Contains(schema, `"svc/b"`) {
		t.Fatalf("planner calls %d, schema %s", planned, schema)
	}
	if want := "cd './svc/b' && go build ./... && go vet ./calc && go test -count=1 ./calc"; rep.GateCmd != want {
		t.Fatalf("gate %q, want %q", rep.GateCmd, want)
	}
	if rep.Toolchain != "go (manifest svc/b/go.mod)" || rep.Status != StatusReadyForReviewUnjudged {
		t.Fatalf("toolchain %q, status %s, err %s", rep.Toolchain, rep.Status, rep.Error)
	}
}

// Спека autonomous-plan «Подпроект не из списка»: ошибка возвращается планировщику.
func TestPlanSubprojectNotListed(t *testing.T) {
	repo := spRepo(t)
	var prompts []string
	exe := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		prompts = append(prompts, req.Prompt)
		return executor.ExecResult{StructuredOutput: json.RawMessage(`{"class":"bugfix","workflow":"best_of_n","gate_mode":"red_green","pkgs":["./calc"],"gate_cmd":"","task":"t","rationale":"r","project":"other"}`)}, nil
	}}
	_, err := NewEngine(exe, tcrProber()).PlanTask(context.Background(), PlanSpec{TaskID: "sp-pl", RepoRoot: repo, Request: "r", Config: testConfig()})
	if !errors.Is(err, ErrPlanFailed) || !strings.Contains(err.Error(), "project") {
		t.Fatalf("err = %v", err)
	}
	if len(prompts) != 3 || !strings.Contains(prompts[0], "svc/a (go)") || !strings.Contains(prompts[1], `project: "other" is not one of the repository projects`) {
		t.Fatalf("attempts %d", len(prompts))
	}
}

// Спека autonomous-plan «Сохранённый план подпроекта» и «Подпроект сохранённого плана исчез».
func TestDoSavedSubprojectPlan(t *testing.T) {
	repo := spRepo(t)
	planned := 0
	schema := ""
	saved := &planner.Saved{Plan: planner.Plan{Class: "bugfix", Workflow: planner.WorkflowBestOfN, GateMode: "red_green", Pkgs: []string{"./calc"}, Task: "fix Add", Project: "svc/b"}}
	rep, err := NewEngine(spExec(t, "", &planned, &schema), tcrProber()).DoTask(context.Background(), DoSpec{
		PlanSpec: PlanSpec{TaskID: "sp-saved", RepoRoot: repo, Slider: SliderCheap, Config: testConfig()}, Plan: saved, GateTimeout: 2 * time.Minute,
	})
	if err != nil || planned != 0 {
		t.Fatalf("DoTask: %v, planner calls %d", err, planned)
	}
	if !strings.HasPrefix(rep.GateCmd, "cd './svc/b' && ") || rep.Status != StatusReadyForReviewUnjudged {
		t.Fatalf("gate %q, status %s", rep.GateCmd, rep.Status)
	}
	gone := *saved
	gone.Project = "svc/c"
	_, err = NewEngine(spExec(t, "", &planned, &schema), tcrProber()).DoTask(context.Background(), DoSpec{
		PlanSpec: PlanSpec{TaskID: "sp-gone", RepoRoot: repo, Slider: SliderCheap, Config: testConfig()}, Plan: &gone,
	})
	if err == nil || !strings.Contains(err.Error(), "svc/c") {
		t.Fatalf("missing project: %v", err)
	}
	if _, serr := os.Stat(filepath.Join(repo, ".fibe", "runs", "sp-gone")); serr == nil {
		t.Fatal("run started for a missing project")
	}
}

// Спека cli-run «Запуск в подпроекте» и «Подпроект не выбран».
func TestResolveToolchainProject(t *testing.T) {
	repo := spRepo(t)
	spec := RunSpec{RepoRoot: repo, Project: "svc/b", Pkgs: "./calc"}
	if err := resolveToolchain(context.Background(), &spec); err != nil {
		t.Fatal(err)
	}
	if want := "cd './svc/b' && go build ./... && go vet ./calc && go test -count=1 ./calc"; spec.GateCmd != want || spec.Toolchain.Dir != "svc/b" {
		t.Fatalf("gate %q", spec.GateCmd)
	}
	spec = RunSpec{RepoRoot: repo}
	err := resolveToolchain(context.Background(), &spec)
	for _, w := range []string{"--project", "svc/a", "svc/b"} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Fatalf("no project: %v lacks %q", err, w)
		}
	}
	spec = RunSpec{RepoRoot: repo, Project: "nope"}
	if err := resolveToolchain(context.Background(), &spec); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("unknown project: %v", err)
	}
	spec = RunSpec{RepoRoot: repo, Project: "svc/b", Config: tcrConfig(&config.ToolchainConfig{Name: "go"})}
	if err := resolveToolchain(context.Background(), &spec); err == nil || !strings.Contains(err.Error(), "toolchain key") || !strings.Contains(err.Error(), "svc/b") {
		t.Fatalf("project with toolchain key: %v", err)
	}
	// --project в репозитории с манифестом в корне выбирает подпроект.
	rooted := tcrRepo(t, map[string]string{"go.mod": "module r\n", "web/package.json": "{}\n"})
	spec = RunSpec{RepoRoot: rooted, Project: "web"}
	if err := resolveToolchain(context.Background(), &spec); err != nil || spec.GateCmd != "cd './web' && npm test" {
		t.Fatalf("project next to a root manifest: %q %v", spec.GateCmd, err)
	}
}

// Спека candidate-selection «Зонды в Go-подпроекте».
func TestRunNoProbesInSubproject(t *testing.T) {
	repo := spRepo(t)
	ps, err := toolchain.Projects(context.Background(), repo, "")
	if err != nil {
		t.Fatal(err)
	}
	tc, err := toolchain.Pick(ps, "svc/b")
	if err != nil {
		t.Fatal(err)
	}
	exe := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Mode == executor.ModeReadOnly {
			raw := []byte(`{"verdict":"winner","winner":"A","candidates":[{"id":"A","status":"complete","defects":[]}],"summary":"ok"}`)
			return executor.ExecResult{StructuredOutput: raw}, nil
		}
		_ = os.WriteFile(filepath.Join(req.WorkDir, "svc", "b", "calc", "calc.go"), []byte(spCalcOK), 0o644)
		return executor.ExecResult{Turns: 1}, nil
	}}
	rep, err := NewEngine(exe, tcrProber()).RunTask(context.Background(), RunSpec{
		TaskID: "sp-probes", RepoRoot: repo, TaskPrompt: "fix Add", Toolchain: &tc,
		Slider: SliderBalanced, ForceProbes: true, N: 1, GateTimeout: 2 * time.Minute, Config: testConfig(),
	})
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.ProbesUnavailable != ProbesNotInSubproject || rep.Probes != nil || rep.Status != StatusReadyForReview {
		t.Fatalf("probes_unavailable %q, status %s: %s", rep.ProbesUnavailable, rep.Status, rep.Error)
	}
}

// Спека gate-verification «Вывод проверки на красной базе» и «Тест человека на базе».
func TestBaseCheckOutput(t *testing.T) {
	never := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{Turns: 1}, nil
	}}
	run := func(id string, frozen []string) *RunReport {
		repo := tcrRepo(t, map[string]string{"src/v.txt": "bad\n", "t/check.sh": "echo db down; exit 1\n"})
		rep, err := NewEngine(never, tcrProber()).RunTask(context.Background(), RunSpec{
			TaskID: id, RepoRoot: repo, TaskPrompt: "p", FrozenTests: frozen, Slider: SliderCheap, N: 1, GateTimeout: 30 * time.Second,
			Config: tcrConfig(&config.ToolchainConfig{Name: "custom", Check: "sh t/check.sh", Tests: []string{"t/**"}}),
		})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return rep
	}
	if rep := run("sp-red", nil); !strings.Contains(rep.BaseCheckOutput, "db down") || rep.Status == StatusReadyForReview {
		t.Fatalf("base output %q, status %s", rep.BaseCheckOutput, rep.Status)
	}
	if rep := run("sp-frozen", []string{"t/check.sh"}); rep.BaseCheckOutput != "" {
		t.Fatalf("base output with frozen tests: %q", rep.BaseCheckOutput)
	}
}

// Спека project-toolchain «Диагностика монорепозитория».
func TestDoctorSubprojects(t *testing.T) {
	repo := tcrRepo(t, map[string]string{"frontend/package.json": "{}\n", "services/api/go.mod": "module api\n"})
	rep := NewEngine(nil, tcrProber()).DoctorWith(context.Background(), DoctorOptions{RepoRoot: repo, Config: testConfig()})
	var tcCheck *DoctorCheck
	names := map[string]bool{}
	for i, c := range rep.Checks {
		names[c.Name] = true
		if c.Name == "toolchain" {
			tcCheck = &rep.Checks[i]
		}
	}
	if tcCheck == nil || !tcCheck.OK || !strings.Contains(tcCheck.Details, "frontend (node)") || !strings.Contains(tcCheck.Details, "services/api (go)") {
		t.Fatalf("toolchain check: %+v", tcCheck)
	}
	if !names["cli:npm"] || !names["cli:go"] {
		t.Fatalf("programs of the subprojects are not checked: %+v", rep.Checks)
	}
}

// project-toolchain «Планировщик без набора»: без подпроектов — отказ до планировщика.
func TestPlanWithoutProjects(t *testing.T) {
	exe := &stubExecutor{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
		t.Fatal("planner was called")
		return executor.ExecResult{}, nil
	}}
	repo := tcrRepo(t, map[string]string{"main.c": "int main(){}\n"})
	_, err := NewEngine(exe, tcrProber()).PlanTask(context.Background(), PlanSpec{TaskID: "pl", RepoRoot: repo, Request: "r", Config: testConfig()})
	if !errors.Is(err, ErrNoToolchain) || !strings.Contains(err.Error(), "subdirectories") {
		t.Fatalf("plan err = %v", err)
	}
}

// Программа подпроекта для doctor — без перехода в каталог.
func TestToolchainProgramSubproject(t *testing.T) {
	ps, err := toolchain.Projects(context.Background(), tcrRepo(t, map[string]string{"web/package.json": "{}\n"}), "")
	if err != nil || len(ps) != 1 {
		t.Fatalf("%v %v", ps, err)
	}
	if got := toolchainProgram(&ps[0]); got != "npm" {
		t.Fatalf("program %q", got)
	}
}

// Спека autonomous-plan «Задача фронтенда в монорепозитории»: подпроект node
// без pkgs, гейт — npm test в его каталоге; setup и deps там же. npm — заглушка.
// CDPATH пользователя не уводит гейт в чужой каталог (ревью).
func TestDoFrontendSubproject(t *testing.T) {
	bin := t.TempDir()
	npm := "#!/bin/sh\ncase \"$1\" in\nci|install) mkdir -p node_modules && echo dep > node_modules/dep.txt ;;\ntest) test -f node_modules/dep.txt && grep -q ok src/v.js ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(npm), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Чужое дерево с тем же каталогом: с CDPATH «cd frontend» ушёл бы туда.
	decoy := t.TempDir()
	tcrWrite(t, filepath.Join(decoy, "frontend", "src", "v.js"), "ok\n")
	t.Setenv("CDPATH", decoy)
	repo := tcrRepo(t, map[string]string{
		".gitignore":                 "node_modules/\n",
		"frontend/package.json":      "{}\n",
		"frontend/package-lock.json": "{}\n",
		"frontend/src/v.js":          "bad\n",
		"svc/api/go.mod":             "module api\n",
	})
	planned := 0
	exe := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Mode == executor.ModeReadOnly {
			planned++
			return executor.ExecResult{StructuredOutput: json.RawMessage(`{"class":"bugfix","workflow":"best_of_n","gate_mode":"red_green","pkgs":[],"gate_cmd":"","task":"fix v in frontend","rationale":"r","project":"frontend"}`)}, nil
		}
		if _, err := os.Stat(filepath.Join(req.WorkDir, "frontend", "node_modules", "dep.txt")); err != nil {
			t.Errorf("no dependencies in the candidate copy: %v", err)
		}
		_ = os.WriteFile(filepath.Join(req.WorkDir, "frontend", "src", "v.js"), []byte("ok\n"), 0o644)
		return executor.ExecResult{Turns: 1}, nil
	}}
	rep, err := NewEngine(exe, tcrProber()).DoTask(context.Background(), DoSpec{
		PlanSpec:    PlanSpec{TaskID: "sp-front", RepoRoot: repo, Request: "fix v", Slider: SliderCheap, Config: testConfig()},
		GateTimeout: time.Minute,
	})
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if planned != 1 || rep.GateCmd != "cd './frontend' && npm test" || rep.Toolchain != "node (manifest frontend/package.json)" {
		t.Fatalf("planner calls %d, gate %q, toolchain %q", planned, rep.GateCmd, rep.Toolchain)
	}
	if rep.Status != StatusReadyForReviewUnjudged || rep.BaseCheckOutput == "" && rep.Status != StatusReadyForReviewUnjudged {
		t.Fatalf("status %s: %s", rep.Status, rep.Error)
	}
}
