package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Тесты на находки повторного ревью (голова cb46a60): change improve-ux-and-resilience, задача 8.1.

// runRepairJudgeUnavailable: первый судья — all_incomplete, repair(1) зелёный, судья repair-кандидата упёрся в лимит.
func runRepairJudgeUnavailable(t *testing.T, repoDir, taskID string) *RunReport {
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
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	if err != nil {
		t.Fatalf("подготовительный RunTask: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable || rep.Repair == nil || !rep.Repair.GatePassed {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE с зелёным repair, получили status=%s repair=%v", rep.Status, rep.Repair != nil)
	}
	return rep
}

// Судья ответил, а сборка ветки упала: NEEDS_HUMAN с ошибкой, а не JUDGE_UNAVAILABLE —
// оплаченный ответ не должен вести к повторным платным fibe select.
func TestSelectTaskFailureAfterJudgeAnswerIsNeedsHuman(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "sel-brfail")

	ex := &selectExec{answer: func() executor.ExecResult {
		// Пока судья «думает», кто-то создаёт ветку результата — сборка ветки после ответа упадёт.
		cmd := exec.Command("git", "branch", "fibe/sel-brfail")
		cmd.Dir = repoDir
		_ = cmd.Run()
		return judgeAnswer("winner", "B")
	}}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-brfail"))
	if err == nil {
		t.Fatalf("сбой сборки ветки после ответа судьи должен быть ошибкой выполнения")
	}
	if rep == nil {
		t.Fatalf("при сбое после ответа судьи отчёт должен возвращаться")
	}
	if rep.Status != StatusNeedsHuman {
		t.Fatalf("ожидали NEEDS_HUMAN, получили %s", rep.Status)
	}
	if rep.JudgeUnavailable != "" || strings.TrimSpace(rep.Error) == "" {
		t.Fatalf("ожидали пустой judge_unavailable и текст ошибки в error: judge_unavailable=%q error=%q", rep.JudgeUnavailable, rep.Error)
	}
	if rep.PaidCalls != prev.PaidCalls+1 {
		t.Fatalf("ответ судьи учитывается в paid_calls: было %d, стало %d", prev.PaidCalls, rep.PaidCalls)
	}
	m := readReportMap(t, prev.RunDir)
	if m["status"] != "NEEDS_HUMAN" {
		t.Fatalf("report.json: status=%v", m["status"])
	}
	if s, _ := m["error"].(string); strings.TrimSpace(s) == "" {
		t.Fatalf("report.json: error должен содержать текст сбоя")
	}

	again := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
	if _, err := NewEngine(again, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-brfail")); err == nil || !strings.Contains(err.Error(), "NEEDS_HUMAN") {
		t.Fatalf("повторный fibe select должен отказывать по статусу NEEDS_HUMAN, получили %v", err)
	}
	if again.judgeCalls != 0 {
		t.Fatalf("повторный fibe select не должен вызывать судью")
	}
}

// Repair-кандидат в отчёте есть, но красный: ошибка с упоминанием repair до вызова судьи.
func TestSelectTaskRejectsRedRepair(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runRepairJudgeUnavailable(t, repoDir, "sel-redrep")
	m := readReportMap(t, prev.RunDir)
	repair, _ := m["repair"].(map[string]any)
	if repair == nil {
		t.Fatalf("подготовка: в report.json нет repair")
	}
	repair["gate_passed"] = false
	writeReportMap(t, prev.RunDir, m)

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-redrep"))
	if err == nil || !strings.Contains(err.Error(), "repair") {
		t.Fatalf("ожидали ошибку с упоминанием repair, получили %v", err)
	}
	if ex.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться")
	}
}

// Патч repair-кандидата не читается: ошибка с упоминанием repair до вызова судьи.
func TestSelectTaskRejectsMissingRepairPatch(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runRepairJudgeUnavailable(t, repoDir, "sel-norep")
	if err := os.Remove(filepath.Join(prev.RunDir, "repair1.patch")); err != nil {
		t.Fatal(err)
	}

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-norep"))
	if err == nil || !strings.Contains(err.Error(), "repair") {
		t.Fatalf("ожидали ошибку с упоминанием repair, получили %v", err)
	}
	if ex.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться")
	}
}

// fibe select по repair-кандидату не трогает repair1.patch и repair1.gate.log.
func TestSelectTaskKeepsRepairArtifacts(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runRepairJudgeUnavailable(t, repoDir, "sel-keeprep")
	patchPath := filepath.Join(prev.RunDir, "repair1.patch")
	logPath := filepath.Join(prev.RunDir, "repair1.gate.log")
	if err := os.WriteFile(logPath, []byte("ЛОГ ГЕЙТА repair1"), 0o644); err != nil {
		t.Fatal(err)
	}
	patchBefore := readFile(t, patchPath)

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-keeprep"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusReadyForReview || rep.WinnerIndex != prev.Repair.Index {
		t.Fatalf("ожидали победителя repair #%d, получили #%d %s", prev.Repair.Index, rep.WinnerIndex, rep.Status)
	}
	if got := readFile(t, patchPath); got != patchBefore {
		t.Fatalf("repair1.patch изменён")
	}
	if got := readFile(t, logPath); got != "ЛОГ ГЕЙТА repair1" {
		t.Fatalf("repair1.gate.log затёрт: %q", got)
	}
}
