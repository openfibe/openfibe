package selector

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Замороженные тесты change'а keep-probe-files: матрица несёт тексты всех собранных
// зондов и вывод каждой ячейки, которая не прошла.

const (
	plFailOne = "package demo_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/demo\"\n)\n\nfunc TestProbeHuge(t *testing.T) {\n\tif got := demo.Clamp(-5); got != 0 {\n\t\tt.Fatalf(\"got %d, want 0\", got)\n\t}\n}\n"
	plNoBuild = "package sub_test\n\nimport \"testing\"\n\nfunc TestProbeBuild(t *testing.T) { noSuchName() }\n"
	// plClampWrong — «зелёный» патч, на котором plFailOne падает.
	plClampWrong = "diff --git a/calc.go b/calc.go\n--- a/calc.go\n+++ b/calc.go\n@@ -3 +3 @@\n-func Clamp(x int) int { return x }\n+func Clamp(x int) int { return x + 0 }\n"
)

func plRun(t *testing.T, repo *gitx.Repo, base string, files map[string]string, patches []string, env sandbox.Env, timeout time.Duration) *ProbeMatrix {
	t.Helper()
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		for name, content := range files {
			writeIn(t, req.WorkDir, name, content)
		}
		return executor.ExecResult{}, nil
	}}
	var groups []UniqueGroup
	for i, p := range patches {
		groups = append(groups, UniqueGroup{Label: string(rune('A' + i)), Representative: swarm.CandidateResult{Index: i + 1, GatePassed: true, Patch: p}})
	}
	pm, err := RunBlindProbes(context.Background(), repo, ex, ProbeOptions{
		TaskID: "pl", TaskPrompt: "Clamp обрезает отрицательные до 0", FrozenBase: base,
		AuthorFamily: "qwen", ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups: groups, GateTimeout: timeout, Sandbox: env,
	})
	if err != nil {
		t.Fatalf("RunBlindProbes: %v", err)
	}
	return pm
}

func plWantLog(t *testing.T, pm *ProbeMatrix, rel string, cand int, part string) {
	t.Helper()
	if got := pm.Logs[rel][cand]; !strings.Contains(got, part) {
		t.Errorf("лог %s на c%d должен содержать %q, получили %q", rel, cand, part, got)
	}
}

// Сценарии «Зонд прошёл не у всех», «Зонд в подкаталоге не собрался».
func TestProbeMatrixKeepsSourcesAndLogs(t *testing.T) {
	repo, base := initFilterRepo(t)
	const one, two = "fibe_probe_01_test.go", "sub/fibe_probe_02_test.go"
	files := map[string]string{one: plFailOne, two: plNoBuild}
	pm := plRun(t, repo, base, files, []string{plClampWrong, clampPatch}, nil, 60*time.Second)

	if len(pm.Sources) != 2 {
		t.Fatalf("собранных зондов: %d, нужно 2", len(pm.Sources))
	}
	for name, content := range files {
		if string(pm.Sources[name]) != content {
			t.Errorf("текст %s отличается:\n%s", name, pm.Sources[name])
		}
	}
	plWantLog(t, pm, one, 1, "got -5, want 0")
	if log, ok := pm.Logs[one][2]; ok {
		t.Errorf("у пройденной ячейки лога нет, получили %q", log)
	}
	plWantLog(t, pm, two, 1, "noSuchName")
	plWantLog(t, pm, two, 2, "noSuchName")

	// Матрица для судьи и выбор зондов для ветки прежние.
	if len(pm.FileNames) != 1 || pm.FileNames[0] != one || pm.Results[one][1] != "fail" || pm.Results[one][2] != "pass" {
		t.Errorf("матрица: %v %v", pm.FileNames, pm.Results)
	}
	if len(pm.SkippedFiles) != 1 || pm.SkippedFiles[0] != two {
		t.Errorf("SkippedFiles: %v", pm.SkippedFiles)
	}
	if got := pm.PassingFilesFor(2); len(got) != 1 || string(got[one]) != plFailOne {
		t.Errorf("зонды для ветки: %v", got)
	}
}

// Сценарий «Копия кандидата заражена».
func TestProbeLogsNameTaint(t *testing.T) {
	repo, base := initFilterRepo(t)
	const one, two = "fibe_probe_01_test.go", "fibe_probe_02_test.go"
	pm := plRun(t, repo, base, map[string]string{one: filterPassProbe, two: plFailOne}, []string{clampPatch, clampPatch}, &ptaintEnv{}, 60*time.Second)
	plWantLog(t, pm, one, 1, "FAIL")
	plWantLog(t, pm, one, 1, sandbox.ErrTainted.Error())
	plWantLog(t, pm, two, 1, "probe not run: working copy of c1 is tainted")
	if len(pm.Logs[one]) != 1 || len(pm.Logs[two]) != 1 {
		t.Errorf("логи только у c1: %v", pm.Logs)
	}
}

// Сценарий «Путь зонда подменён».
func TestProbeLogsNameReplacedPath(t *testing.T) {
	repo, base := initFilterRepo(t)
	const rel = "out/fibe_probe_01_test.go"
	link := ppfLinkPatch("out", t.TempDir())
	pm := plRun(t, repo, base, map[string]string{rel: "package out\n"}, []string{link, clampPatch}, nil, 60*time.Second)
	if pm.Results[rel][1] != "fail" {
		t.Fatalf("ячейка c1: %v", pm.Results)
	}
	plWantLog(t, pm, rel, 1, "probe not run: path is not a regular file inside the working copy")
}

// Сценарий «Ячейка не уложилась в срок». plSlowEnv — ячейка, не уложившаяся в срок.
type plSlowEnv struct{ ptaintEnv }

func (e *plSlowEnv) Run(context.Context, string, string, ...string) (proc.Result, error) {
	return proc.Result{ExitCode: -1, TimedOut: true, Stdout: []byte("=== RUN TestProbeHuge\n")}, context.DeadlineExceeded
}

func TestProbeLogsNameTimeout(t *testing.T) {
	repo, base := initFilterRepo(t)
	const rel = "fibe_probe_01_test.go"
	pm := plRun(t, repo, base, map[string]string{rel: plFailOne}, []string{clampPatch}, &plSlowEnv{}, 60*time.Second)
	plWantLog(t, pm, rel, 1, "=== RUN TestProbeHuge")
	plWantLog(t, pm, rel, 1, "probe timed out")
}
