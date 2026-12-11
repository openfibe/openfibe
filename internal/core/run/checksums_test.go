package run

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// add-run-checksums: fibe run записывает в report.json блок artifact_sha256 —
// SHA-256 содержимого task.md, c<N>.patch и repair1.patch, которое пишет прогон.

func csSum(data string) string {
	h := sha256.Sum256([]byte(data))
	return hex.EncodeToString(h[:])
}

// csSums возвращает блок artifact_sha256 из report.json каталога прогона.
func csSums(t *testing.T, runDir string) map[string]string {
	t.Helper()
	raw, ok := readReportMap(t, runDir)["artifact_sha256"].(map[string]any)
	if !ok {
		t.Fatalf("в report.json нет блока artifact_sha256")
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		s, _ := v.(string)
		out[k] = s
	}
	return out
}

func csKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// csAssertFileSum проверяет, что сумма name в блоке совпадает с SHA-256 файла каталога прогона.
func csAssertFileSum(t *testing.T, runDir string, sums map[string]string, name string) {
	t.Helper()
	if got, want := sums[name], csSum(readFile(t, filepath.Join(runDir, name))); got != want {
		t.Fatalf("artifact_sha256[%q] = %q, а SHA-256 файла — %q", name, got, want)
	}
}

// csRepairRun: три зелёных кандидата, первый судья — all_incomplete, repair(1) зелёный,
// судья repair-кандидата упёрся в лимит (JUDGE_UNAVAILABLE).
func csRepairRun(t *testing.T, repoDir, taskID string) *RunReport {
	t.Helper()
	var judgeCalls int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			return rateLimited(rateLimitText), nil
		}
		if strings.Contains(req.Prompt, "Findings of the previous check") {
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte(repairVariant), 0o644)
			return executor.ExecResult{ExitCode: 0}, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	spec := uxSpec(repoDir, taskID)
	spec.N = 3
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("подготовительный RunTask: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable || rep.Repair == nil || !rep.Repair.GatePassed || len(rep.Candidates) != 3 {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE с тремя кандидатами и зелёным repair, получили status=%s cands=%d repair=%v", rep.Status, len(rep.Candidates), rep.Repair != nil)
	}
	return rep
}

func TestRunTaskArtifactSumsMatchFiles(t *testing.T) {
	repoDir := initDemoRepo(t)
	rep := csRepairRun(t, repoDir, "cs-files")
	sums := csSums(t, rep.RunDir)
	want := []string{"c1.patch", "c2.patch", "c3.patch", "repair1.patch", "task.md"}
	if got := csKeys(sums); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ключи artifact_sha256 = %v, ожидали ровно %v (логи гейта не входят)", got, want)
	}
	for _, name := range want {
		csAssertFileSum(t, rep.RunDir, sums, name)
	}
	for name, v := range sums {
		if len(v) != 64 || strings.ToLower(v) != v {
			t.Fatalf("сумма %s — 64 символа в нижнем шестнадцатеричном виде, получили %q", name, v)
		}
	}
}

func TestRunTaskArtifactSumOfTaskAfterTestAuthor(t *testing.T) {
	repoDir := initDemoRepo(t)
	rec := &taRecorder{}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "cs-ta", SliderCheap))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.TestAuthor == nil || len(rep.TestAuthor.Files) == 0 {
		t.Fatalf("подготовка: попытка test_author должна быть принята, отчёт %+v", rep.TestAuthor)
	}
	task := readFile(t, filepath.Join(rep.RunDir, "task.md"))
	if !strings.Contains(task, taTestFile) {
		t.Fatalf("подготовка: task.md должен быть дополнен строкой о тестах test_author:\n%s", task)
	}
	sums := csSums(t, rep.RunDir)
	csAssertFileSum(t, rep.RunDir, sums, "task.md")
	if sums["task.md"] == csSum(uxTaskPrompt) {
		t.Fatalf("сумма task.md должна быть от дополненного текста, а не от исходного")
	}
}

func TestRunTaskArtifactSumOfTaskWhenWriteFails(t *testing.T) {
	skipIfRoot(t)
	rep, err, runDir, _ := taskStaleRun(t, "cs-task-ro", func() executor.ExecResult { return judgeAnswer("winner", "B") })
	if err != nil || rep == nil {
		t.Fatalf("сбой записи task.md не ошибка прогона: rep=%v err=%v", rep, err)
	}
	if got := csSums(t, runDir)["task.md"]; got != csSum(uxTaskPrompt) {
		t.Fatalf("artifact_sha256[task.md] = %q, ожидали SHA-256 текста задачи этого прогона %q", got, csSum(uxTaskPrompt))
	}
}

// csStalePatchRun: два зелёных кандидата, судья упёрся в лимит; во время вызова судьи
// в каталоге прогона оказываются report.json и c1.patch прошлого прогона, c1.patch и каталог
// доступны только для чтения — новый c1.patch не записать и не удалить, а report.json перезаписать можно.
func csStalePatchRun(t *testing.T, taskID string) (*RunReport, string, string) {
	t.Helper()
	skipIfRoot(t)
	repoDir := initDemoRepo(t)
	runDir := runDirOf(repoDir, taskID)
	t.Cleanup(func() { _ = os.Chmod(runDir, 0o755) })
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if err := os.WriteFile(filepath.Join(runDir, "report.json"), []byte("{}"), 0o644); err != nil {
				t.Errorf("report.json прошлого прогона: %v", err)
			}
			plantStale(t, filepath.Join(runDir, "c1.patch"), staleMarker)
			if err := os.Chmod(runDir, 0o555); err != nil {
				t.Errorf("chmod каталога прогона: %v", err)
			}
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, _ := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	if rep == nil || rep.Status != StatusJudgeUnavailable || len(rep.Candidates) != 2 {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE с двумя кандидатами, получили %+v", rep)
	}
	if got := readFile(t, filepath.Join(runDir, "c1.patch")); got != staleMarker {
		t.Fatalf("подготовка: на месте c1.patch должен остаться файл прошлого прогона, получили %q", got)
	}
	if st, _ := readReportMap(t, runDir)["status"].(string); st != string(StatusJudgeUnavailable) {
		t.Fatalf("подготовка: report.json должен быть перезаписан этим прогоном, status=%q", st)
	}
	return rep, runDir, repoDir
}

func TestRunTaskArtifactSumWhenStalePatchUndeletable(t *testing.T) {
	rep, runDir, _ := csStalePatchRun(t, "cs-stale")
	sums := csSums(t, runDir)
	var c1 string
	for _, c := range rep.Candidates {
		if c.Index == 1 {
			c1 = c.Patch
		}
	}
	if c1 == "" {
		t.Fatalf("подготовка: у кандидата 1 нет патча")
	}
	if sums["c1.patch"] != csSum(c1) {
		t.Fatalf("artifact_sha256[c1.patch] должен быть суммой патча этого прогона %q, получили %q", csSum(c1), sums["c1.patch"])
	}
	if sums["c1.patch"] == csSum(staleMarker) {
		t.Fatalf("сумма c1.patch не должна описывать файл прошлого прогона")
	}
}
