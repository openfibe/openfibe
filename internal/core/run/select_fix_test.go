package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Тесты на находки ревью двумя моделями (голова 8497b30): change improve-ux-and-resilience, задачи 7.1–7.2.

// fibe select читает и пишет отчёт в каталоге текущего репозитория, а не по run_dir из старого отчёта:
// иначе после переноса репозитория paid_calls не растёт и потолок MaxPaidCalls обходится.
func TestSelectTaskWritesToActualRunDirAfterRepoMove(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "sel-moved")

	movedDir := filepath.Join(t.TempDir(), "moved-repo")
	if err := os.Rename(repoDir, movedDir); err != nil {
		t.Fatalf("перенос репозитория: %v", err)
	}

	ex := &selectExec{answer: func() executor.ExecResult { return rateLimited(rateLimitText) }}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(movedDir, "sel-moved"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	wantDir := filepath.Join(movedDir, ".fibe", "runs", "sel-moved")
	if rep.RunDir != wantDir {
		t.Fatalf("RunDir должен указывать на фактический каталог прогона %s, получили %s", wantDir, rep.RunDir)
	}
	m := readReportMap(t, wantDir)
	if v, _ := m["paid_calls"].(float64); int(v) != prev.PaidCalls+1 {
		t.Fatalf("paid_calls в фактическом report.json должен вырасти на 1: было %d, стало %v", prev.PaidCalls, m["paid_calls"])
	}
	if _, err := os.Stat(prev.RunDir); !os.IsNotExist(err) {
		t.Fatalf("старый каталог прогона %s не должен создаваться заново (err=%v)", prev.RunDir, err)
	}
}

// fibe select не стирает данные исходного прогона: матрица оплаченных зондов и wall_sec сохраняются.
func TestSelectTaskPreservesProbesAndWallSec(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "sel-keep")
	m := readReportMap(t, prev.RunDir)
	m["probes"] = map[string]any{
		"file_names": []any{"fibe_probe_01_test.go"},
		"results":    map[string]any{"fibe_probe_01_test.go": map[string]any{"1": "pass", "2": "fail"}},
	}
	m["wall_sec"] = 123.5
	writeReportMap(t, prev.RunDir, m)

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-keep"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW, получили %s", rep.Status)
	}
	after := readReportMap(t, prev.RunDir)
	if v, _ := after["wall_sec"].(float64); v != 123.5 {
		t.Fatalf("wall_sec исходного прогона должен сохраниться (123.5), получили %v", after["wall_sec"])
	}
	probes, _ := after["probes"].(map[string]any)
	names, _ := probes["file_names"].([]any)
	if len(names) != 1 || names[0] != "fibe_probe_01_test.go" {
		t.Fatalf("матрица зондов исходного прогона должна сохраниться, получили %v", after["probes"])
	}
}

// fibe select не трогает c*.patch и c*.gate.log: если патч не прочитался, лог гейта не затирается,
// а пустой файл патча не создаётся.
func TestSelectTaskDoesNotTouchCandidateArtifacts(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "sel-art")
	c1Patch := filepath.Join(prev.RunDir, "c1.patch")
	c1Log := filepath.Join(prev.RunDir, "c1.gate.log")
	if err := os.Remove(c1Patch); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c1Log, []byte("ЛОГ ГЕЙТА c1"), 0o644); err != nil {
		t.Fatal(err)
	}
	c2Log := readFile(t, filepath.Join(prev.RunDir, "c2.gate.log"))
	taskMd := readFile(t, filepath.Join(prev.RunDir, "task.md"))

	// Без c1.patch остаётся единственная группа A = c2.
	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-art"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.WinnerIndex != 2 {
		t.Fatalf("ожидали победителя c2, получили #%d", rep.WinnerIndex)
	}
	if got := readFile(t, c1Log); got != "ЛОГ ГЕЙТА c1" {
		t.Fatalf("c1.gate.log затёрт: %q", got)
	}
	if _, err := os.Stat(c1Patch); !os.IsNotExist(err) {
		t.Fatalf("отсутствовавший c1.patch не должен создаваться (err=%v)", err)
	}
	if got := readFile(t, filepath.Join(prev.RunDir, "c2.gate.log")); got != c2Log {
		t.Fatalf("c2.gate.log изменён")
	}
	if got := readFile(t, filepath.Join(prev.RunDir, "task.md")); got != taskMd {
		t.Fatalf("task.md изменён")
	}
}

const repairVariant = "package demo\n\n// Add — исправлено repair(1).\nfunc Add(a, b int) int {\n\tsum := a + b\n\treturn sum\n}\n"

// Если в отчёте есть repair-кандидат, fibe select судит только его (как RunTask после all_incomplete)
// и не перевешивает уже вынесенный all_incomplete по кандидатам роя.
func TestSelectTaskJudgesOnlyRepairCandidate(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	var judgeCalls int32
	first := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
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
	prev, err := NewEngine(first, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "sel-repair"))
	if err != nil {
		t.Fatalf("подготовительный RunTask: %v", err)
	}
	if prev.Status != StatusJudgeUnavailable || prev.Repair == nil {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE после repair(1), получили status=%s repair=%v", prev.Status, prev.Repair != nil)
	}

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-repair"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	prompt := ex.prompt()
	if !strings.Contains(prompt, "=== Candidate A ===") || strings.Contains(prompt, "=== Candidate B ===") {
		t.Fatalf("судья должен получить ровно одного кандидата (repair)")
	}
	if !strings.Contains(prompt, "sum := a + b") {
		t.Fatalf("единственный кандидат судьи должен быть repair-патчем")
	}
	if rep.Status != StatusReadyForReview || rep.WinnerIndex != prev.Repair.Index {
		t.Fatalf("ожидали победителя repair #%d и READY_FOR_REVIEW, получили #%d %s", prev.Repair.Index, rep.WinnerIndex, rep.Status)
	}
	if calc := gitShow(t, repoDir, "fibe/sel-repair:calc.go"); !strings.Contains(calc, "sum := a + b") {
		t.Fatalf("ветка должна содержать repair-патч:\n%s", calc)
	}
	if strings.TrimSpace(readFile(t, filepath.Join(rep.RunDir, "repair1.patch"))) == "" {
		t.Fatalf("repair1.patch должен остаться на диске")
	}
}

// Событие task_done при JUDGE_UNAVAILABLE несёт причину отказа (design §1).
func TestRunTaskTaskDoneCarriesJudgeUnavailableReason(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "ev-ju")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовка: err=%v status=%v", err, rep)
	}
	last := rec.events[len(rec.events)-1]
	if last.Kind != EventTaskDone || last.Status != StatusJudgeUnavailable {
		t.Fatalf("последним должно быть task_done со статусом JUDGE_UNAVAILABLE, получили %+v", last)
	}
	if !strings.Contains(last.Reason, "weekly limit") {
		t.Fatalf("task_done при JUDGE_UNAVAILABLE должен нести причину отказа, получили %q", last.Reason)
	}
}
