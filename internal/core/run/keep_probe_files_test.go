package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Замороженные тесты change'а keep-probe-files: зонды и вывод непройденных ячеек
// лежат в каталоге прогона.

const (
	kpFail    = "package demo_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/demo\"\n)\n\nfunc TestProbeSum(t *testing.T) {\n\tif got := demo.Add(2, 2); got != 5 {\n\t\tt.Fatalf(\"got %d, want 5\", got)\n\t}\n}\n"
	kpNoBuild = "package sub_test\n\nimport \"testing\"\n\nfunc TestProbeBuild(t *testing.T) { noSuchName() }\n"
)

// kpExec: probe_author пишет пройденный, упавший и не собравшийся зонды; судья отвечает answer.
func kpExec(t *testing.T, answer func() executor.ExecResult) *stubExecutor {
	return &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isProbeCall(req):
			for rel, content := range map[string]string{
				"fibe_probe_01_test.go":     pcNewProbe,
				"fibe_probe_02_test.go":     kpFail,
				"sub/fibe_probe_03_test.go": kpNoBuild,
			} {
				p := filepath.Join(req.WorkDir, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Error(err)
				}
				if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
					t.Error(err)
				}
			}
			return executor.ExecResult{}, nil
		case isJudgeCall(req):
			return answer(), nil
		}
		writeFix(req)
		return executor.ExecResult{}, nil
	}}
}

// kpFiles — содержимое каталога probes прогона по относительным путям.
func kpFiles(t *testing.T, runDir string) map[string]string {
	t.Helper()
	root := filepath.Join(runDir, "probes")
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		data, err := os.ReadFile(path)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return out
}

func kpCheck(t *testing.T, runDir string) {
	t.Helper()
	got := kpFiles(t, runDir)
	for rel, want := range map[string]string{
		"fibe_probe_01_test.go": pcNewProbe, "fibe_probe_02_test.go": kpFail, "sub/fibe_probe_03_test.go": kpNoBuild,
	} {
		if got[rel] != want {
			t.Errorf("probes/%s отличается от написанного probe_author:\n%s", rel, got[rel])
		}
	}
	for rel, part := range map[string]string{
		"fibe_probe_02_test.go.c1.log": "got 4, want 5", "fibe_probe_02_test.go.c2.log": "got 4, want 5",
		"sub/fibe_probe_03_test.go.c1.log": "noSuchName", "sub/fibe_probe_03_test.go.c2.log": "noSuchName",
	} {
		if !strings.Contains(got[rel], part) {
			t.Errorf("probes/%s должен содержать %q, получили %q", rel, part, got[rel])
		}
	}
	if len(got) != 7 {
		t.Errorf("в probes %d файлов, нужно 7: %v", len(got), got)
	}
}

// Сценарии «Зонд прошёл не у всех», «Зонд в подкаталоге не собрался», «Зонды прошлого прогона».
func TestRunKeepsProbeFiles(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	stale := filepath.Join(repoDir, ".fibe", "runs", "kp", "probes", "old", "fibe_probe_99_test.go.c1.log")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("прошлый прогон"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec := uxSpec(repoDir, "kp")
	spec.ForceProbes = true
	keep := false
	spec.KeepProbes = &keep // настройка — про коммит в ветке, каталога прогона не касается
	rep, err := NewEngine(kpExec(t, func() executor.ExecResult { return judgeAnswer("winner", "A") }), uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Status != StatusReadyForReview {
		t.Fatalf("RunTask: %v, %+v", err, rep)
	}
	kpCheck(t, rep.RunDir)
	// []byte уходит в JSON как base64, поэтому проверяются сами поля.
	probes, _ := readReportMap(t, rep.RunDir)["probes"].(map[string]any)
	for key := range probes {
		if !slices.Contains([]string{"file_names", "skipped_files", "tampered_files", "results", "exec_result"}, key) {
			t.Errorf("лишнее поле probes.%s в report.json", key)
		}
	}
}

// Сценарий «Новый прогон без зондов»: каталог прошлого прогона не трогается.
func TestRunWithoutProbesKeepsOldProbeFiles(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	old := filepath.Join(repoDir, ".fibe", "runs", "kp-old", "probes")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "fibe_probe_99_test.go"), []byte("прошлый прогон"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := NewEngine(kpExec(t, func() executor.ExecResult { return judgeAnswer("winner", "A") }), uxProber()).RunTask(context.Background(), uxSpec(repoDir, "kp-old"))
	if err != nil || rep.Status != StatusReadyForReview {
		t.Fatalf("RunTask: %v, %+v", err, rep)
	}
	if got := kpFiles(t, rep.RunDir); len(got) != 1 || got["fibe_probe_99_test.go"] != "прошлый прогон" {
		t.Fatalf("файлы прошлого прогона изменены: %v", got)
	}
	if _, ok := readReportMap(t, rep.RunDir)["probes"]; ok {
		t.Fatal("в отчёте прогона без зондов не должно быть probes")
	}
}

// Сценарий «Прерывание после шага зондов».
func TestInterruptedRunKeepsProbeFiles(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := kpExec(t, func() executor.ExecResult { cancel(); return executor.ExecResult{} })
	spec := uxSpec(initDemoRepo(t), "kp-int")
	spec.ForceProbes = true
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, spec)
	if !errors.Is(err, context.Canceled) || rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("ожидали INTERRUPTED: %v, %+v", err, rep)
	}
	kpCheck(t, rep.RunDir)
}

// Сценарий «fibe select».
func TestSelectKeepsProbeFiles(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	spec := uxSpec(repoDir, "kp-sel")
	spec.ForceProbes = true
	spec.MaxPaidCalls = 3
	rep, _ := NewEngine(kpExec(t, func() executor.ExecResult { return rateLimited(rateLimitText) }), uxProber()).RunTask(context.Background(), spec)
	if rep == nil || rep.Status != StatusJudgeUnavailable {
		t.Fatalf("ожидали JUDGE_UNAVAILABLE: %+v", rep)
	}
	kpCheck(t, rep.RunDir)
	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	sel, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "kp-sel"))
	if err != nil || sel.Status != StatusReadyForReview {
		t.Fatalf("SelectTask: %v, %+v", err, sel)
	}
	kpCheck(t, rep.RunDir)
}

// Сценарий «Записать нельзя»: каталог probes закрыт для записи.
func TestRunSurvivesUnwritableProbeDir(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	repoDir := initDemoRepo(t)
	probes := filepath.Join(repoDir, ".fibe", "runs", "kp-ro", "probes")
	if err := os.MkdirAll(probes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(probes, "old.log"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(probes, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(probes, 0o755) })
	spec := uxSpec(repoDir, "kp-ro")
	spec.ForceProbes = true
	rep, err := NewEngine(kpExec(t, func() executor.ExecResult { return judgeAnswer("winner", "A") }), uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Status != StatusReadyForReview || rep.Branch != "fibe/kp-ro" {
		t.Fatalf("сбой записи зондов не должен менять исход: %v, %+v", err, rep)
	}
	if got := kpFiles(t, rep.RunDir); len(got) != 1 {
		t.Fatalf("каталог должен был остаться закрытым: %v", got)
	}
}
