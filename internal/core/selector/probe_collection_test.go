package selector

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

const (
	oldRootProbe = "package demo_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/demo\"\n)\n\nfunc TestProbeOldIdentity(t *testing.T) {\n\tif demo.Clamp(5) != 5 {\n\t\tt.Fatal(\"старый зонд\")\n\t}\n}\n"
	oldPkgAProbe = "package a_test\n\nimport \"testing\"\n\nfunc TestProbeOldA(t *testing.T) {}\n"
	newNegProbe  = "package demo_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/demo\"\n)\n\nfunc TestProbeNewNegative(t *testing.T) {\n\tif got := demo.Clamp(-5); got != 0 {\n\t\tt.Fatalf(\"got %d, want 0\", got)\n\t}\n}\n"
	clampPatch   = "diff --git a/calc.go b/calc.go\n--- a/calc.go\n+++ b/calc.go\n@@ -3 +3 @@\n-func Clamp(x int) int { return x }\n+func Clamp(x int) int { if x < 0 { return 0 }; return x }\n"
)

// initProbeRepo создаёт базу, в которой уже закоммичены зонды прошлых задач.
func initProbeRepo(t *testing.T) (*gitx.Repo, string) {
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
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun("init", "-q", "-b", "main")
	gitRun("config", "user.name", "test")
	gitRun("config", "user.email", "test@local")
	write("go.mod", "module example.com/demo\n\ngo 1.22\n")
	write("calc.go", "package demo\n\nfunc Clamp(x int) int { return x }\n")
	write("util.go", "package demo\n\nconst Limit = 100\n")
	write("a/a.go", "package a\n\nconst A = 1\n")
	write("fibe_probe_01_test.go", oldRootProbe)
	write("a/fibe_probe_01_test.go", oldPkgAProbe)
	write(".gitignore", "ignored/\n")
	gitRun("add", "-A")
	gitRun("commit", "-qm", "base with old probes")

	repo := gitx.NewRepo(dir)
	sha, err := repo.ResolveRef(context.Background(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return repo, sha
}

func writeIn(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Errorf("mkdir %s: %v", rel, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Errorf("запись %s: %v", rel, err)
	}
}

func runProbes(t *testing.T, repo *gitx.Repo, base string, author func(req executor.ExecRequest)) (*ProbeMatrix, error) {
	t.Helper()
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		author(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	return RunBlindProbes(context.Background(), repo, ex, ProbeOptions{
		TaskID:       "pc",
		TaskPrompt:   "Clamp обрезает отрицательные до 0",
		FrozenBase:   base,
		AuthorFamily: "qwen",
		ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups: []UniqueGroup{
			{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: clampPatch}},
		},
		GateTimeout: 30 * time.Second,
	})
}

func resultKeys(pm *ProbeMatrix) []string {
	keys := make([]string, 0, len(pm.Results))
	for k := range pm.Results {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Зонды прошлых задач из базы не попадают в матрицу; новизна определяется путём;
// не-зонды и файлы под .gitignore не собираются; промпт предупреждает о старых зондах.
func TestRunBlindProbesCollectsOnlyNewProbes(t *testing.T) {
	repo, base := initProbeRepo(t)
	var prompt string
	pm, err := runProbes(t, repo, base, func(req executor.ExecRequest) {
		prompt = req.Prompt
		writeIn(t, req.WorkDir, "fibe_probe_02_test.go", newNegProbe)
		// Одноимённый с зондом базы файл, но в новом каталоге, — новый зонд.
		writeIn(t, req.WorkDir, "b/fibe_probe_01_test.go", "package b_test\n\nimport \"testing\"\n\nfunc TestProbeNewB(t *testing.T) {}\n")
		// Новые файлы не по шаблону и под .gitignore зондами не считаются.
		writeIn(t, req.WorkDir, "extra_test.go", "package demo_test\n")
		writeIn(t, req.WorkDir, "notes.txt", "заметки")
		writeIn(t, req.WorkDir, "ignored/fibe_probe_09_test.go", "package ignored_test\n\nimport \"testing\"\n\nfunc TestProbeIgnored(t *testing.T) {}\n")
	})
	if err != nil {
		t.Fatalf("RunBlindProbes: %v", err)
	}
	want := []string{"b/fibe_probe_01_test.go", "fibe_probe_02_test.go"}
	if !reflect.DeepEqual(pm.FileNames, want) {
		t.Fatalf("FileNames: получили %v, ожидали только новые зонды %v", pm.FileNames, want)
	}
	if got := resultKeys(pm); !reflect.DeepEqual(got, want) {
		t.Fatalf("Results: получили ключи %v, ожидали %v", got, want)
	}
	if len(pm.SkippedFiles) != 0 {
		t.Fatalf("отброшенных зондов быть не должно, получили %v", pm.SkippedFiles)
	}
	if len(pm.TamperedFiles) != 0 {
		t.Fatalf("файлы базы не менялись — TamperedFiles должен быть пуст, получили %v", pm.TamperedFiles)
	}
	if pm.Results["fibe_probe_02_test.go"][1] != "pass" || pm.Results["b/fibe_probe_01_test.go"][1] != "pass" {
		t.Fatalf("новые зонды должны пройти на кандидате: %+v", pm.Results)
	}
	passing := pm.PassingFilesFor(1)
	if _, ok := passing["fibe_probe_01_test.go"]; ok || len(passing) != 2 {
		t.Fatalf("в ветку идут только новые зонды, получили %d файлов", len(passing))
	}
	if !strings.Contains(prompt, "probes of past tasks") {
		t.Fatalf("промпт probe_author должен предупреждать о зондах прошлых задач, получили:\n%s", prompt)
	}
}

// Правки probe_author в файлах базы не участвуют в оценке и фиксируются в TamperedFiles.
func TestRunBlindProbesIgnoresAndReportsBaseChanges(t *testing.T) {
	repo, base := initProbeRepo(t)
	pm, err := runProbes(t, repo, base, func(req executor.ExecRequest) {
		// Переписан закоммиченный зонд (теперь он падает), удалён файл базы, переименован зонд базы.
		writeIn(t, req.WorkDir, "fibe_probe_01_test.go", "package demo_test\n\nimport \"testing\"\n\nfunc TestProbeOldIdentity(t *testing.T) { t.Fatal(\"подмена\") }\n")
		if err := os.Remove(filepath.Join(req.WorkDir, "util.go")); err != nil {
			t.Errorf("удаление util.go: %v", err)
		}
		if err := os.Rename(filepath.Join(req.WorkDir, "a", "fibe_probe_01_test.go"), filepath.Join(req.WorkDir, "a", "fibe_probe_05_test.go")); err != nil {
			t.Errorf("переименование: %v", err)
		}
		writeIn(t, req.WorkDir, "fibe_probe_02_test.go", newNegProbe)
	})
	if err != nil {
		t.Fatalf("нарушение probe_author не должно быть ошибкой выполнения: %v", err)
	}
	wantTampered := []string{"a/fibe_probe_01_test.go", "fibe_probe_01_test.go", "util.go"}
	if !reflect.DeepEqual(pm.TamperedFiles, wantTampered) {
		t.Fatalf("TamperedFiles: получили %v, ожидали %v (отсортированы)", pm.TamperedFiles, wantTampered)
	}
	if _, ok := pm.Results["fibe_probe_01_test.go"]; ok {
		t.Fatalf("переписанный зонд базы не должен оцениваться: %+v", pm.Results)
	}
	// Новый зонд того же вызова используется и проходит: подменённый файл в оценку не попал.
	if pm.Results["fibe_probe_02_test.go"][1] != "pass" {
		t.Fatalf("новый зонд должен пройти на кандидате, получили %+v (skipped=%v)", pm.Results, pm.SkippedFiles)
	}
	// Переименованный зонд базы под новым путём рассматривается как новый зонд прогона
	// (он может быть отброшен как некомпилируемый из-за дубля оставшегося оригинала).
	considered := append(append([]string{}, pm.FileNames...), pm.SkippedFiles...)
	found := false
	for _, f := range considered {
		if f == "a/fibe_probe_05_test.go" {
			found = true
		}
	}
	if !found {
		t.Fatalf("переименованный зонд должен рассматриваться как новый: file_names=%v skipped=%v", pm.FileNames, pm.SkippedFiles)
	}
	if _, ok := pm.PassingFilesFor(1)["fibe_probe_01_test.go"]; ok {
		t.Fatalf("подменённый зонд базы не должен попадать в ветку")
	}
}

// Только нарушения, без новых зондов: пустая матрица без ошибки.
func TestRunBlindProbesOnlyTamperingGivesEmptyMatrix(t *testing.T) {
	repo, base := initProbeRepo(t)
	pm, err := runProbes(t, repo, base, func(req executor.ExecRequest) {
		writeIn(t, req.WorkDir, "fibe_probe_01_test.go", "package demo_test\n")
	})
	if err != nil {
		t.Fatalf("RunBlindProbes: %v", err)
	}
	if len(pm.FileNames) != 0 || len(pm.Results) != 0 || len(pm.SkippedFiles) != 0 {
		t.Fatalf("матрица должна быть пустой: file_names=%v results=%v skipped=%v", pm.FileNames, pm.Results, pm.SkippedFiles)
	}
	if !reflect.DeepEqual(pm.TamperedFiles, []string{"fibe_probe_01_test.go"}) {
		t.Fatalf("TamperedFiles: получили %v", pm.TamperedFiles)
	}
}

// probe_author ничего не создал и ничего не тронул: зонды базы в матрицу не попадают.
func TestRunBlindProbesNoNewFilesGivesEmptyMatrix(t *testing.T) {
	repo, base := initProbeRepo(t)
	pm, err := runProbes(t, repo, base, func(req executor.ExecRequest) {})
	if err != nil {
		t.Fatalf("RunBlindProbes: %v", err)
	}
	if len(pm.FileNames) != 0 || len(pm.Results) != 0 || len(pm.TamperedFiles) != 0 {
		t.Fatalf("ожидали пустую матрицу без нарушений: file_names=%v results=%v tampered=%v", pm.FileNames, pm.Results, pm.TamperedFiles)
	}
}

// Новизна определяется относительно frozenBase: закоммиченный агентом файл — новый зонд.
func TestRunBlindProbesCountsFilesCommittedByAgent(t *testing.T) {
	repo, base := initProbeRepo(t)
	pm, err := runProbes(t, repo, base, func(req executor.ExecRequest) {
		writeIn(t, req.WorkDir, "fibe_probe_02_test.go", newNegProbe)
		for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "зонды"}} {
			cmd := exec.Command("git", args...)
			cmd.Dir = req.WorkDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("git %v: %v\n%s", args, err, string(out))
			}
		}
	})
	if err != nil {
		t.Fatalf("RunBlindProbes: %v", err)
	}
	if !reflect.DeepEqual(pm.FileNames, []string{"fibe_probe_02_test.go"}) {
		t.Fatalf("FileNames: получили %v, ожидали только закоммиченный агентом новый зонд", pm.FileNames)
	}
	if len(pm.TamperedFiles) != 0 {
		t.Fatalf("TamperedFiles должен быть пуст, получили %v", pm.TamperedFiles)
	}
}
