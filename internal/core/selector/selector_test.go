package selector

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

type stubExec struct {
	fn func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
}

func (s *stubExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	return s.fn(ctx, req)
}

func initSelectorRepo(t *testing.T) (*gitx.Repo, string) {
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

	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/demo\n\ngo 1.22\n")
	write("AGENTS.md", "# Rules\nAlways handle negative numbers.\n")
	write("calc.go", "package demo\n\nfunc Clamp(x int) int { return x }\n")
	gitRun("add", "-A")
	gitRun("commit", "-qm", "base")

	repo := gitx.NewRepo(dir)
	sha, err := repo.ResolveRef(context.Background(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return repo, sha
}

func TestDeduplicateAndSelectCheap(t *testing.T) {
	cands := []swarm.CandidateResult{
		{Index: 1, Lens: swarm.LensSurgical, GatePassed: true, DiffLines: 5, Patch: "diff --git a/x.go b/x.go\nindex 111..222\n@@ -1 +1 @@\n+// comment 1\n+return a + b\n"},
		{Index: 2, Lens: swarm.LensContract, GatePassed: true, DiffLines: 15, Patch: "diff --git a/x.go b/x.go\nindex 333..444\n@@ -10 +10 @@\n+// another comment\n+return a + b\n"},
		{Index: 3, Lens: swarm.LensBoundary, GatePassed: true, DiffLines: 20, Patch: "diff --git a/x.go b/x.go\n@@ -1 +1 @@\n+return safeAdd(a, b)\n"},
	}

	groups := Deduplicate(cands)
	if len(groups) != 2 {
		t.Fatalf("ожидали 2 уникальные группы после дедупликации (c1==c2, c3 отдельно), получили %d", len(groups))
	}
	if len(groups[0].MemberIndices) != 2 {
		t.Fatalf("первая группа должна объединять c1 и c2: %+v", groups[0].MemberIndices)
	}

	// В --cheap выбираем по приоритету ракурсов (boundary > surgical), а НЕ по min(diff_lines=5)!
	v, err := SelectCheap(cands)
	if err != nil {
		t.Fatalf("SelectCheap: %v", err)
	}
	if !v.Unjudged || v.WinnerIndex != 3 {
		t.Fatalf("SelectCheap должен выбрать c3 (boundary) вместо короткого c1 (surgical), получили %+v", v)
	}
}

func TestSelectCheapLensPriority(t *testing.T) {
	order := []swarm.Lens{"contract", "boundary", "surgical", "simplicity", "reliability", "security", "architecture", "performance", "unknown"}
	var candidates []swarm.CandidateResult
	for i := len(order) - 1; i >= 0; i-- {
		candidates = append(candidates, swarm.CandidateResult{
			Index: i + 1, Lens: order[i], GatePassed: true, Patch: "+return " + string(order[i]),
		})
		v, err := SelectCheap(candidates)
		if err != nil {
			t.Fatal(err)
		}
		if !v.Unjudged || v.WinnerIndex != i+1 {
			t.Errorf("expected %s to win without a judge, got %+v", order[i], v)
		}
	}
}

func TestJudgeRunsReadOnlyAndEnforcesCrossFamily(t *testing.T) {
	repo, baseSHA := initSelectorRepo(t)
	groups := []UniqueGroup{
		{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: "+short hack"}},
		{Label: "B", Representative: swarm.CandidateResult{Index: 2, GatePassed: true, Patch: "+full fix"}},
	}

	// Нарушение Cross-Family Rule должно отвергаться до вызова Executor.
	called := false
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		called = true
		if req.Mode != executor.ModeReadOnly {
			t.Errorf("судья обязан запускаться в ModeReadOnly, получили %q", req.Mode)
		}
		if !strings.Contains(req.Prompt, "Candidate A") || !strings.Contains(req.Prompt, "Candidate B") || !strings.Contains(req.Prompt, "AGENTS.md") {
			t.Errorf("в промпте судьи не хватает диффов или AGENTS.md")
		}
		raw, _ := json.Marshal(map[string]any{
			"verdict": "winner",
			"winner":  "B",
			"candidates": []map[string]any{
				{"id": "A", "status": "incomplete", "defects": []string{"пропущен крайний случай"}},
				{"id": "B", "status": "complete", "defects": []string{}},
			},
			"summary": "B полный",
		})
		return executor.ExecResult{StructuredOutput: raw}, nil
	}}

	if _, err := Judge(context.Background(), repo, exec, JudgeOptions{
		TaskID:       "j1",
		TaskPrompt:   "задача",
		FrozenBase:   baseSHA,
		AuthorFamily: "qwen",
		JudgeProfile: config.Profile{Name: "same", Family: "qwen"},
		Groups:       groups,
	}); err == nil || called {
		t.Fatalf("ожидали ошибку Cross-Family до вызова Executor: err=%v called=%v", err, called)
	}

	verdict, err := Judge(context.Background(), repo, exec, JudgeOptions{
		TaskID:       "j2",
		TaskPrompt:   "задача",
		FrozenBase:   baseSHA,
		AuthorFamily: "qwen",
		JudgeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups:       groups,
	})
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if verdict.Verdict != "winner" || verdict.WinnerIndex != 2 {
		t.Fatalf("ожидали winner=c2, получили %+v", verdict)
	}
}

func TestRunBlindProbesIsolatesBadCompileFile(t *testing.T) {
	repo, baseSHA := initSelectorRepo(t)
	ctx := context.Background()

	// Кандидат 1: не обрезает отрицательные числа (неполный).
	// Кандидат 2: обрезает отрицательные числа до 0 (полный).
	patchC1 := "diff --git a/calc.go b/calc.go\n--- a/calc.go\n+++ b/calc.go\n@@ -3 +3 @@\n-func Clamp(x int) int { return x }\n+func Clamp(x int) int { if x > 100 { return 100 }; return x }\n"
	patchC2 := "diff --git a/calc.go b/calc.go\n--- a/calc.go\n+++ b/calc.go\n@@ -3 +3 @@\n-func Clamp(x int) int { return x }\n+func Clamp(x int) int { if x < 0 { return 0 }; if x > 100 { return 100 }; return x }\n"

	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		// Зонд 1 — валидный black-box тест, отличает c2 от c1.
		p1 := "package demo_test\n\nimport (\n\t\"testing\"\n\t\"example.com/demo\"\n)\n\nfunc TestProbeNegative(t *testing.T) {\n\tif got := demo.Clamp(-5); got != 0 {\n\t\tt.Fatalf(\"got %d, want 0\", got)\n\t}\n}\n"
		// Зонд 2 — не компилируется (обращается к несуществующей функции); должен быть отброшен, не сломав зонд 1!
		p2 := "package demo_test\n\nimport \"testing\"\n\nfunc TestProbeBroken(t *testing.T) { _ = nonExistentSymbol() }\n"
		_ = os.WriteFile(filepath.Join(req.WorkDir, "fibe_probe_01_test.go"), []byte(p1), 0o644)
		_ = os.WriteFile(filepath.Join(req.WorkDir, "fibe_probe_02_test.go"), []byte(p2), 0o644)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	pm, err := RunBlindProbes(ctx, repo, exec, ProbeOptions{
		TaskID:       "p1",
		TaskPrompt:   "Clamp в [0, 100]",
		FrozenBase:   baseSHA,
		AuthorFamily: "qwen",
		ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups: []UniqueGroup{
			{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: patchC1}},
			{Label: "B", Representative: swarm.CandidateResult{Index: 2, GatePassed: true, Patch: patchC2}},
		},
		GateTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("RunBlindProbes: %v", err)
	}
	if len(pm.SkippedFiles) != 1 || pm.SkippedFiles[0] != "fibe_probe_02_test.go" {
		t.Fatalf("ожидали отброшенный fibe_probe_02_test.go, получили %v", pm.SkippedFiles)
	}
	if pm.Results["fibe_probe_01_test.go"][1] != "fail" || pm.Results["fibe_probe_01_test.go"][2] != "pass" {
		t.Fatalf("неожиданная матрица зондов: %+v", pm.Results)
	}
	passing := pm.PassingFilesFor(2)
	if len(passing) != 1 {
		t.Fatalf("для c2 должен сохраниться ровно 1 прошедший зонд, получили %d", len(passing))
	}
}
