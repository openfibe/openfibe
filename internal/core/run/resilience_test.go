package run

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/stand"
)

// --- общие хелперы для тестов improve-ux-and-resilience ---

const rateLimitText = "You've hit your weekly limit · resets Dec 7, 9am"

const uxTaskPrompt = "Почини функцию Add"

func uxProber() *stubProber {
	return &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 2, Known: true}}
}

// writeFix пишет корректную реализацию Add; surgical-кандидат — короткую, остальные — с комментарием,
// чтобы после дедупликации получилось две уникальные группы (A = c1, B = c2).
func writeFix(req executor.ExecRequest) {
	if strings.Contains(req.SystemAppend, "surgical") {
		_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
		return
	}
	_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\n// Add складывает два числа.\nfunc Add(a, b int) int {\n\treturn a + b\n}\n"), 0o644)
}

func isJudgeCall(req executor.ExecRequest) bool {
	return req.Mode == executor.ModeReadOnly && req.Profile.Lane == config.LanePaid
}

func isProbeCall(req executor.ExecRequest) bool {
	return req.Mode == executor.ModeTestOnly && req.Profile.Lane == config.LanePaid
}

func isLocalCall(req executor.ExecRequest) bool {
	return req.Profile.Lane == config.LaneFree
}

func judgeAnswer(verdict, winner string) executor.ExecResult {
	cands := []map[string]any{
		{"id": "A", "status": "complete", "defects": []string{}},
		{"id": "B", "status": "complete", "defects": []string{}},
	}
	if verdict == "all_incomplete" {
		cands = []map[string]any{
			{"id": "A", "status": "incomplete", "defects": []string{"нет проверки переполнения"}},
			{"id": "B", "status": "incomplete", "defects": []string{"нет проверки переполнения"}},
		}
	}
	raw, _ := json.Marshal(map[string]any{"verdict": verdict, "winner": winner, "candidates": cands, "summary": "вердикт"})
	return executor.ExecResult{StructuredOutput: raw}
}

func rateLimited(text string) executor.ExecResult {
	return executor.ExecResult{ExitCode: 1, IsError: true, ResultText: text}
}

func uxSpec(repoDir, taskID string) RunSpec {
	return RunSpec{
		TaskID:      taskID,
		RepoRoot:    repoDir,
		TaskPrompt:  uxTaskPrompt,
		GateCmd:     "go test -count=1 ./...",
		GateMode:    gate.ModeRedGreen,
		FrozenTests: []string{"calc_test.go"},
		Slider:      SliderBalanced,
		N:           2,
		GateTimeout: 30 * time.Second,
		Config:      testConfig(),
	}
}

func readReportMap(t *testing.T, runDir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatalf("чтение report.json: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("разбор report.json: %v", err)
	}
	return m
}

func writeReportMap(t *testing.T, runDir string, m map[string]any) {
	t.Helper()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "report.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func branchExists(t *testing.T, repoDir, branch string) bool {
	t.Helper()
	cmd := exec.Command("git", "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	cmd.Dir = repoDir
	return cmd.Run() == nil
}

func gitShow(t *testing.T, repoDir, spec string) string {
	t.Helper()
	cmd := exec.Command("git", "show", spec)
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git show %s: %v\n%s", spec, err, string(out))
	}
	return string(out)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("чтение %s: %v", path, err)
	}
	return string(data)
}

// --- сценарии candidate-selection: недоступность судьи и зондов ---

func TestRunTaskJudgeUnavailableKeepsPatches(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	var localCalls, paidImplCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return rateLimited(rateLimitText), nil
		}
		if isLocalCall(req) {
			atomic.AddInt32(&localCalls, 1)
		} else {
			atomic.AddInt32(&paidImplCalls, 1)
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	rep, err := NewEngine(exec, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "ju-1"))
	if err != nil {
		t.Fatalf("недоступность судьи — штатный исход, а не ошибка: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable {
		t.Fatalf("ожидали статус %s, получили %s", StatusJudgeUnavailable, rep.Status)
	}
	if rep.Status != "JUDGE_UNAVAILABLE" {
		t.Fatalf("строковое значение статуса должно быть JUDGE_UNAVAILABLE, получили %q", rep.Status)
	}
	if !strings.Contains(rep.JudgeUnavailable, "weekly limit") || strings.Contains(rep.JudgeUnavailable, "invalid character") {
		t.Fatalf("JudgeUnavailable должен содержать текст отказа, а не ошибку разбора: %q", rep.JudgeUnavailable)
	}
	if rep.Error != "" {
		t.Fatalf("при недоступности судьи поле Error должно быть пустым, получили %q", rep.Error)
	}
	if rep.Branch != "" || branchExists(t, repoDir, "fibe/ju-1") {
		t.Fatalf("ветка fibe/ju-1 не должна создаваться при недоступности судьи")
	}
	if rep.Repair != nil || rep.Escalated || atomic.LoadInt32(&paidImplCalls) != 0 {
		t.Fatalf("repair(1) и эскалация не должны запускаться: repair=%v escalated=%v paidImpl=%d", rep.Repair != nil, rep.Escalated, paidImplCalls)
	}
	if got := atomic.LoadInt32(&localCalls); got != 2 {
		t.Fatalf("ожидали ровно 2 локальных вызова (только best_of_2), получили %d", got)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("отказавший вызов судьи учитывается в PaidCalls: ожидали 1, получили %d", rep.PaidCalls)
	}

	for _, f := range []string{"c1.patch", "c2.patch", "report.json"} {
		if s := readFile(t, filepath.Join(rep.RunDir, f)); strings.TrimSpace(s) == "" {
			t.Fatalf("артефакт %s пуст", f)
		}
	}
	if got := readFile(t, filepath.Join(rep.RunDir, "task.md")); got != uxTaskPrompt {
		t.Fatalf("task.md должен совпадать с текстом задачи, получили %q", got)
	}

	m := readReportMap(t, rep.RunDir)
	if m["status"] != "JUDGE_UNAVAILABLE" {
		t.Fatalf("report.json: status=%v", m["status"])
	}
	for _, k := range []string{"base_sha", "frozen_sha"} {
		if s, _ := m[k].(string); len(s) < 7 {
			t.Fatalf("report.json: поле %s должно содержать SHA, получили %v", k, m[k])
		}
	}
	if m["base_sha"] == m["frozen_sha"] {
		t.Fatalf("при незакоммиченном замороженном тесте frozen_sha должен отличаться от base_sha")
	}
	if v, _ := m["max_paid_calls"].(float64); v != 4 {
		t.Fatalf("report.json: max_paid_calls для --balanced должен быть 4, получили %v", m["max_paid_calls"])
	}
	if s, _ := m["judge_unavailable"].(string); !strings.Contains(s, "weekly limit") {
		t.Fatalf("report.json: judge_unavailable=%v", m["judge_unavailable"])
	}
}

func TestRunTaskRepairJudgeUnavailable(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	var judgeCalls, paidImplCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			return rateLimited(rateLimitText), nil
		}
		if !isLocalCall(req) {
			atomic.AddInt32(&paidImplCalls, 1)
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	rep, err := NewEngine(exec, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "ju-rep"))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable {
		t.Fatalf("отказ судьи на repair-кандидате должен давать %s, получили %s", StatusJudgeUnavailable, rep.Status)
	}
	if rep.Repair == nil || !rep.Repair.GatePassed {
		t.Fatalf("repair(1) должен быть выполнен и зелёным")
	}
	if strings.TrimSpace(readFile(t, filepath.Join(rep.RunDir, "repair1.patch"))) == "" {
		t.Fatalf("repair1.patch должен быть сохранён")
	}
	if rep.Escalated || atomic.LoadInt32(&paidImplCalls) != 0 {
		t.Fatalf("эскалация не должна запускаться при недоступном судье")
	}
	if rep.Branch != "" || branchExists(t, repoDir, "fibe/ju-rep") {
		t.Fatalf("ветка не должна создаваться")
	}
	if rep.PaidCalls != 2 {
		t.Fatalf("ожидали PaidCalls=2 (судья + судья repair), получили %d", rep.PaidCalls)
	}
}

func TestRunTaskProbesUnavailableContinuesWithoutProbes(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	var probeCalls int32
	var judgePrompt string
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isProbeCall(req) {
			atomic.AddInt32(&probeCalls, 1)
			return rateLimited(rateLimitText), nil
		}
		if isJudgeCall(req) {
			judgePrompt = req.Prompt
			return judgeAnswer("winner", "B"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	spec := uxSpec(repoDir, "pu-1")
	spec.ForceProbes = true
	rep, err := NewEngine(exec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("отказ probe_author не должен останавливать задачу: %v", err)
	}
	if atomic.LoadInt32(&probeCalls) != 1 {
		t.Fatalf("ожидали 1 вызов probe_author, получили %d", probeCalls)
	}
	if rep.Status != StatusReadyForReview || rep.Branch != "fibe/pu-1" || rep.WinnerIndex != 2 {
		t.Fatalf("задача должна завершиться по вердикту судьи: status=%s branch=%s winner=%d", rep.Status, rep.Branch, rep.WinnerIndex)
	}
	if rep.BranchCommits != 1 {
		t.Fatalf("без зондов ветка должна состоять из одного коммита, получили %d", rep.BranchCommits)
	}
	if rep.Probes != nil {
		t.Fatalf("матрица зондов должна отсутствовать при отказе probe_author")
	}
	if !strings.Contains(rep.ProbesUnavailable, "weekly limit") {
		t.Fatalf("ProbesUnavailable должен содержать текст отказа, получили %q", rep.ProbesUnavailable)
	}
	if strings.Contains(judgePrompt, "probe tests") {
		t.Fatalf("судья не должен получать матрицу зондов при их отказе")
	}
	if rep.PaidCalls != 2 {
		t.Fatalf("ожидали PaidCalls=2 (зонды + судья), получили %d", rep.PaidCalls)
	}
	m := readReportMap(t, rep.RunDir)
	if s, _ := m["probes_unavailable"].(string); !strings.Contains(s, "weekly limit") {
		t.Fatalf("report.json: probes_unavailable=%v", m["probes_unavailable"])
	}
}

func TestRunTaskMalformedJudgeAnswerIsError(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return executor.ExecResult{ExitCode: 0, ResultText: "это не JSON"}, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	rep, err := NewEngine(exec, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "bad-judge"))
	if err == nil {
		t.Fatalf("некорректный ответ доступного судьи должен оставаться ошибкой выполнения")
	}
	if rep != nil && rep.Status == StatusJudgeUnavailable {
		t.Fatalf("некорректный ответ без флага ошибки не должен давать %s", StatusJudgeUnavailable)
	}
}
