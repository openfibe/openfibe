package selector

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Второй вариант исправления Clamp — для проверки ячеек на двух кандидатах.
const clampPatchMax = "diff --git a/calc.go b/calc.go\n--- a/calc.go\n+++ b/calc.go\n@@ -3 +3 @@\n-func Clamp(x int) int { return x }\n+func Clamp(x int) int { return max(x, 0) }\n"

const (
	filterPassProbe     = "package demo_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/demo\"\n)\n\nfunc TestProbePassNegative(t *testing.T) {\n\tif got := demo.Clamp(-5); got != 0 {\n\t\tt.Fatalf(\"got %d, want 0\", got)\n\t}\n}\n"
	filterMixedProbe    = "package demo_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/demo\"\n)\n\nfunc TestProbeMixedOK(t *testing.T) {\n\tif demo.Clamp(3) != 3 {\n\t\tt.Fatal(\"Clamp(3)\")\n\t}\n}\n\nfunc TestProbeMixedBad(t *testing.T) {\n\tif demo.Clamp(5) != 6 {\n\t\tt.Fatal(\"намеренно неверное ожидание\")\n\t}\n}\n"
	filterSubtestProbe  = "package demo_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/demo\"\n)\n\nfunc TestProbeSub(t *testing.T) {\n\tt.Run(\"ok\", func(t *testing.T) {\n\t\tif demo.Clamp(-1) != 0 {\n\t\t\tt.Fatal(\"Clamp(-1)\")\n\t\t}\n\t})\n\tt.Run(\"bad\", func(t *testing.T) {\n\t\tif demo.Clamp(7) != 8 {\n\t\t\tt.Fatal(\"намеренно неверное ожидание\")\n\t\t}\n\t})\n}\n"
	filterExampleProbe  = "package demo_test\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/demo\"\n)\n\nfunc ExampleClamp() {\n\tfmt.Println(demo.Clamp(-1))\n\t// Output: 1\n}\n"
	filterNoTestsProbe  = "package demo_test\n\nfunc probeHelperOnly() int { return 1 }\n"
	filterMainOnlyProbe = "package demo_test\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n"
	filterSyntaxProbe   = "package demo_test\n\nimport \"testing\"\n\nfunc TestProbeBroken(t *testing.T) {\n"
)

// initFilterRepo создаёт базу, в пакете которой есть тест, падающий при любом запуске.
func initFilterRepo(t *testing.T) (*gitx.Repo, string) {
	t.Helper()
	dir := t.TempDir()
	gitRun := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun("init", "-q", "-b", "main")
	gitRun("config", "user.name", "test")
	gitRun("config", "user.email", "test@local")
	write("go.mod", "module example.com/demo\n\ngo 1.22\n")
	write("calc.go", "package demo\n\nfunc Clamp(x int) int { return x }\n")
	write("existing_test.go", "package demo\n\nimport \"testing\"\n\nfunc TestExistingAlwaysFails(t *testing.T) {\n\tt.Fatal(\"существующий тест пакета падает всегда\")\n}\n")
	gitRun("add", "-A")
	gitRun("commit", "-qm", "base with failing package test")

	repo := gitx.NewRepo(dir)
	sha, err := repo.ResolveRef(context.Background(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return repo, sha
}

// Ячейка матрицы выполняет только тесты файла зонда: падающий тест пакета
// не влияет на результат, тесты/подтесты/примеры зонда выполняются,
// файл без тестов оценивается по компиляции, неразбираемый — compile_error.
func TestRunBlindProbesRunsOnlyProbeTests(t *testing.T) {
	repo, base := initFilterRepo(t)
	files := map[string]string{
		"fibe_probe_01_test.go": filterPassProbe,
		"fibe_probe_02_test.go": filterMixedProbe,
		"fibe_probe_03_test.go": filterSubtestProbe,
		"fibe_probe_04_test.go": filterExampleProbe,
		"fibe_probe_05_test.go": filterNoTestsProbe,
		"fibe_probe_06_test.go": filterMainOnlyProbe,
		"fibe_probe_07_test.go": filterSyntaxProbe,
	}
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		for name, content := range files {
			writeIn(t, req.WorkDir, name, content)
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	pm, err := RunBlindProbes(context.Background(), repo, ex, ProbeOptions{
		TaskID:       "pf",
		TaskPrompt:   "Clamp обрезает отрицательные до 0",
		FrozenBase:   base,
		AuthorFamily: "qwen",
		ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups: []UniqueGroup{
			{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: clampPatch}},
			{Label: "B", Representative: swarm.CandidateResult{Index: 2, GatePassed: true, Patch: clampPatchMax}},
		},
		GateTimeout: 60 * time.Second,
	})
	if err != nil {
		t.Fatalf("RunBlindProbes: %v", err)
	}

	want := map[string]string{
		"fibe_probe_01_test.go": "pass",
		"fibe_probe_02_test.go": "fail",
		"fibe_probe_03_test.go": "fail",
		"fibe_probe_04_test.go": "fail",
		"fibe_probe_05_test.go": "pass",
		"fibe_probe_06_test.go": "pass",
	}
	for file, w := range want {
		res, ok := pm.Results[file]
		if !ok {
			t.Errorf("%s: нет в матрице (skipped=%v)", file, pm.SkippedFiles)
			continue
		}
		for _, idx := range []int{1, 2} {
			if got := res[idx]; got != w {
				t.Errorf("%s на c%d: %q, want %q", file, idx, got, w)
			}
		}
	}

	const broken = "fibe_probe_07_test.go"
	if _, ok := pm.Results[broken]; ok {
		t.Errorf("%s не должен попасть в матрицу: %v", broken, pm.Results[broken])
	}
	found := false
	for _, f := range pm.SkippedFiles {
		if f == broken {
			found = true
		}
	}
	if !found {
		t.Errorf("%s нет в SkippedFiles: %v", broken, pm.SkippedFiles)
	}
	if len(pm.FileNames) != len(want) {
		t.Errorf("FileNames = %v, want %d файлов", pm.FileNames, len(want))
	}
}
