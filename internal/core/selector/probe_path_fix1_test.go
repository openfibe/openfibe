package selector

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-sandbox, правки по ревью 8d536ab (m3, design §14): файл зонда не пишется
// по пути, который патч кандидата сделал символической ссылкой.

// ppfEnv отвечает вместо гейта «зелёный» и следит, чтобы к моменту запуска
// ячейки каталог вне рабочей копии оставался нетронутым.
type ppfEnv struct {
	mu      sync.Mutex
	outside string
	want    string // ожидаемое содержимое каталога outside (имена через запятую)
	leaked  []string
	calls   int
}

func ppfList(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Errorf("чтение %s: %v", dir, err)
		return ""
	}
	out := ""
	for _, e := range entries {
		out += e.Name() + ","
	}
	return out
}

func (e *ppfEnv) Run(_ context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls++
	entries, _ := os.ReadDir(e.outside)
	got := ""
	for _, en := range entries {
		got += en.Name() + ","
	}
	if got != e.want {
		e.leaked = append(e.leaked, got)
	}
	return proc.Result{Stdout: []byte("ok\n")}, nil
}

func (e *ppfEnv) Check(context.Context) error { return nil }
func (e *ppfEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

// ppfLinkPatch — патч, добавляющий символическую ссылку rel -> target.
func ppfLinkPatch(rel, target string) string {
	return "diff --git a/" + rel + " b/" + rel + "\nnew file mode 120000\n--- /dev/null\n+++ b/" + rel +
		"\n@@ -0,0 +1 @@\n+" + target + "\n\\ No newline at end of file\n"
}

func ppfRun(t *testing.T, rel, probe, c1Patch string, env *ppfEnv) *ProbeMatrix {
	t.Helper()
	repo, base := initProbeRepo(t)
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		writeIn(t, req.WorkDir, rel, probe)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	pm, err := RunBlindProbes(context.Background(), repo, ex, ProbeOptions{
		TaskID:       "ppf",
		TaskPrompt:   "Clamp обрезает отрицательные до 0",
		FrozenBase:   base,
		AuthorFamily: "qwen",
		ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups: []UniqueGroup{
			{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: c1Patch}},
			{Label: "B", Representative: swarm.CandidateResult{Index: 2, GatePassed: true, Patch: clampPatch}},
		},
		GateTimeout: 60 * time.Second,
		Sandbox:     env,
	})
	if err != nil {
		t.Fatalf("RunBlindProbes: %v", err)
	}
	if pm == nil {
		t.Fatal("матрица зондов пуста")
	}
	return pm
}

func TestProbeDirSymlinkOutsideIsFailWithoutWrite(t *testing.T) {
	outside := t.TempDir()
	env := &ppfEnv{outside: outside}
	rel := "lnk/fibe_probe_01_test.go"
	probe := "package lnk_test\n\nimport \"testing\"\n\nfunc TestProbeLnk(t *testing.T) {}\n"
	pm := ppfRun(t, rel, probe, clampPatch+ppfLinkPatch("lnk", outside), env)

	if got := ppfList(t, outside); got != "" {
		t.Fatalf("файл зонда записан по ссылке вне рабочей копии: %s", got)
	}
	if len(env.leaked) != 0 {
		t.Fatalf("к запуску ячейки каталог вне рабочей копии изменён: %v", env.leaked)
	}
	res := pm.Results[rel]
	if res[1] != "fail" {
		t.Fatalf("ячейка кандидата с подменённым путём зонда должна быть fail: %v (skipped=%v)", res, pm.SkippedFiles)
	}
	if res[2] != "pass" {
		t.Fatalf("ячейка кандидата с обычным каталогом идёт через гейт как прежде: %v", res)
	}
}

func TestProbeFileSymlinkIsFailAndTargetIntact(t *testing.T) {
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("важное\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &ppfEnv{outside: outside, want: "victim.txt,"}
	rel := "a/fibe_probe_02_test.go"
	probe := "package a_test\n\nimport \"testing\"\n\nfunc TestProbeNewA(t *testing.T) {}\n"
	pm := ppfRun(t, rel, probe, clampPatch+ppfLinkPatch(rel, victim), env)

	data, err := os.ReadFile(victim)
	if err != nil || string(data) != "важное\n" {
		t.Fatalf("файл по ссылке изменён или удалён: %q, %v", data, err)
	}
	if len(env.leaked) != 0 {
		t.Fatalf("к запуску ячейки каталог вне рабочей копии изменён: %v", env.leaked)
	}
	res := pm.Results[rel]
	if res[1] != "fail" || res[2] != "pass" {
		t.Fatalf("ячейки: %v, нужны c1=fail, c2=pass (skipped=%v)", res, pm.SkippedFiles)
	}
}
