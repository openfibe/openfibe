package run

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// add-run-checksums: fibe select сверяет task.md и патчи с artifact_sha256 из report.json
// до вызова судьи; отказ ничего не тратит и не меняет.

// csSnapshot — содержимое файлов каталога прогона (отсутствующий файл — пустая строка с меткой).
func csSnapshot(t *testing.T, runDir string, names ...string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(names))
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(runDir, n))
		if err != nil {
			out[n] = "<нет файла>"
			continue
		}
		out[n] = string(data)
	}
	return out
}

func csWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// csAssertRefused проверяет отказ fibe select по контрольной сумме файла name:
// ошибка называет файл и report.json, ни одного вызова исполнителя, ветки нет.
func csAssertRefused(t *testing.T, err error, ex *selectExec, repoDir, taskID, name string) {
	t.Helper()
	if err == nil {
		t.Fatalf("ожидали отказ по контрольной сумме %s, ошибки нет", name)
	}
	if !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "report.json") {
		t.Fatalf("ошибка должна называть %s и report.json, получили %v", name, err)
	}
	if ex.judgeCalls != 0 || ex.localCalls != 0 || ex.otherCalls != 0 {
		t.Fatalf("при отказе по сумме исполнитель не вызывается: judge=%d local=%d other=%d", ex.judgeCalls, ex.localCalls, ex.otherCalls)
	}
	if branchExists(t, repoDir, "fibe/"+taskID) {
		t.Fatalf("при отказе по сумме ветка fibe/%s не создаётся", taskID)
	}
}

func winnerB() executor.ExecResult { return judgeAnswer("winner", "B") }

func TestSelectTaskRejectsTaskFromOtherRun(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "cs-sel-task")
	// Новый fibe run с тем же --id записал свой task.md и был убит до первого сохранения.
	csWrite(t, filepath.Join(prev.RunDir, "task.md"), "Совсем другая задача нового прогона")
	names := []string{"report.json", "task.md", "c1.patch", "c2.patch", "judge.json"}
	before := csSnapshot(t, prev.RunDir, names...)

	ex := &selectExec{answer: winnerB}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-task"))
	csAssertRefused(t, err, ex, repoDir, "cs-sel-task", "task.md")
	if after := csSnapshot(t, prev.RunDir, names...); !reflect.DeepEqual(before, after) {
		t.Fatalf("отказ по сумме не должен менять файлы каталога прогона")
	}

	// С --spec task.md не сверяется: судья получает текст из --spec.
	const override = "Текст задачи прошлого прогона из --spec"
	spec := selectSpec(repoDir, "cs-sel-task")
	spec.TaskPrompt = override
	ex2 := &selectExec{answer: winnerB}
	rep, err := NewEngine(ex2, uxProber()).SelectTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("с --spec отказа по task.md быть не должно: %v", err)
	}
	if ex2.judgeCalls != 1 || !strings.Contains(ex2.prompt(), override) {
		t.Fatalf("судья должен получить текст из --spec: вызовов %d", ex2.judgeCalls)
	}
	if rep.Status != StatusReadyForReview || !branchExists(t, repoDir, "fibe/cs-sel-task") {
		t.Fatalf("с --spec ветка создаётся: status=%s", rep.Status)
	}
}

func TestSelectTaskRejectsStalePatchUndeletable(t *testing.T) {
	_, runDir, repoDir := csStalePatchRun(t, "cs-sel-stale")
	before := paidCallsOnDisk(t, runDir)
	ex := &selectExec{answer: winnerB}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-stale"))
	csAssertRefused(t, err, ex, repoDir, "cs-sel-stale", "c1.patch")
	if after := paidCallsOnDisk(t, runDir); after != before {
		t.Fatalf("paid_calls не должен меняться: было %v, стало %v", before, after)
	}
}

func TestSelectTaskRejectsChangedPatchAndKeepsRunDir(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "cs-sel-c1")
	csWrite(t, filepath.Join(prev.RunDir, "c1.patch"), readFile(t, filepath.Join(prev.RunDir, "c1.patch"))+"\n"+staleMarker+"\n")
	names := []string{"report.json", "task.md", "c1.patch", "c2.patch", "judge.json"}
	before := csSnapshot(t, prev.RunDir, names...)

	ex := &selectExec{answer: winnerB}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-c1"))
	csAssertRefused(t, err, ex, repoDir, "cs-sel-c1", "c1.patch")
	if after := csSnapshot(t, prev.RunDir, names...); !reflect.DeepEqual(before, after) {
		t.Fatalf("отказ по сумме не должен менять report.json, judge.json, task.md и патчи")
	}
}

func TestSelectTaskRejectsChangedRepairPatch(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runRepairJudgeUnavailable(t, repoDir, "cs-sel-rep")
	p := filepath.Join(prev.RunDir, "repair1.patch")
	csWrite(t, p, readFile(t, p)+"\n"+staleMarker+"\n")
	before := paidCallsOnDisk(t, prev.RunDir)

	ex := &selectExec{answer: judgeOnlyA}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-rep"))
	csAssertRefused(t, err, ex, repoDir, "cs-sel-rep", "repair1.patch")
	if after := paidCallsOnDisk(t, prev.RunDir); after != before {
		t.Fatalf("paid_calls не должен меняться: было %v, стало %v", before, after)
	}
}

func TestSelectTaskRejectsPatchWithoutSum(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "cs-sel-nokey")
	m := readReportMap(t, prev.RunDir)
	sums, ok := m["artifact_sha256"].(map[string]any)
	if !ok {
		t.Fatalf("подготовка: в report.json нет блока artifact_sha256")
	}
	delete(sums, "c2.patch")
	writeReportMap(t, prev.RunDir, m)

	ex := &selectExec{answer: winnerB}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-nokey"))
	csAssertRefused(t, err, ex, repoDir, "cs-sel-nokey", "c2.patch")
}

func TestSelectTaskIgnoresMismatchOfNonGreenCandidate(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "cs-sel-red")
	// Кандидат 2 — с непройденным гейтом; его патч не совпадает с суммой.
	m := readReportMap(t, prev.RunDir)
	for _, c := range m["candidates"].([]any) {
		cm := c.(map[string]any)
		if idx, _ := cm["index"].(float64); idx == 2 {
			cm["gate_passed"] = false
		}
	}
	writeReportMap(t, prev.RunDir, m)
	csWrite(t, filepath.Join(prev.RunDir, "c2.patch"), staleMarker)

	ex := &selectExec{answer: judgeOnlyA}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-red"))
	if err != nil {
		t.Fatalf("несовпадение у незелёного кандидата не мешает выбору: %v", err)
	}
	if ex.judgeCalls != 1 || strings.Contains(ex.prompt(), staleMarker) {
		t.Fatalf("судья вызывается один раз и только по зелёным кандидатам: вызовов %d", ex.judgeCalls)
	}
	if rep.Status != StatusReadyForReview || !branchExists(t, repoDir, "fibe/cs-sel-red") {
		t.Fatalf("ожидали ветку и READY_FOR_REVIEW, получили %s", rep.Status)
	}
	if calc := gitShow(t, repoDir, "fibe/cs-sel-red:calc.go"); !strings.Contains(calc, surgicalLine) {
		t.Fatalf("ветка должна содержать патч кандидата 1:\n%s", calc)
	}
}

func TestSelectTaskNamesFirstMismatch(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "cs-sel-two")
	csWrite(t, filepath.Join(prev.RunDir, "task.md"), "Другая задача")
	csWrite(t, filepath.Join(prev.RunDir, "c2.patch"), staleMarker)

	ex := &selectExec{answer: winnerB}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-two"))
	csAssertRefused(t, err, ex, repoDir, "cs-sel-two", "task.md")
	if strings.Contains(err.Error(), "c2.patch") {
		t.Fatalf("ошибка называет первый несовпавший файл (task.md), а не c2.patch: %v", err)
	}
}

func TestSelectTaskMatchingSumsSelectsAndKeepsBlock(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "cs-sel-ok")
	sumsBefore := readReportMap(t, prev.RunDir)["artifact_sha256"]
	if sumsBefore == nil {
		t.Fatalf("подготовка: в report.json нет блока artifact_sha256")
	}

	ex := &selectExec{answer: winnerB}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-ok"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if ex.judgeCalls != 1 || rep.Status != StatusReadyForReview || rep.PaidCalls != prev.PaidCalls+1 || !branchExists(t, repoDir, "fibe/cs-sel-ok") {
		t.Fatalf("совпавшие суммы — выбор как раньше: judge=%d status=%s paid=%d", ex.judgeCalls, rep.Status, rep.PaidCalls)
	}
	if after := readReportMap(t, rep.RunDir)["artifact_sha256"]; !reflect.DeepEqual(sumsBefore, after) {
		t.Fatalf("блок artifact_sha256 должен перейти в новый report.json без изменений:\nдо    %v\nпосле %v", sumsBefore, after)
	}
}

func TestSelectTaskWithoutSumsWorksAsBefore(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "cs-sel-old")
	m := readReportMap(t, prev.RunDir)
	delete(m, "artifact_sha256")
	writeReportMap(t, prev.RunDir, m)
	csWrite(t, filepath.Join(prev.RunDir, "c1.patch"), readFile(t, filepath.Join(prev.RunDir, "c1.patch"))+"\n"+staleMarker+"\n")

	ex := &selectExec{answer: winnerB}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-old"))
	if err != nil {
		t.Fatalf("отчёт без контрольных сумм выбирается как раньше: %v", err)
	}
	if ex.judgeCalls != 1 || rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали вызов судьи и READY_FOR_REVIEW, получили judge=%d status=%s", ex.judgeCalls, rep.Status)
	}
	if _, ok := readReportMap(t, rep.RunDir)["artifact_sha256"]; ok {
		t.Fatalf("fibe select не добавляет artifact_sha256 в отчёт без блока")
	}
}

func TestSelectTaskMissingFilesWithSumsAsBefore(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "cs-sel-gone")
	for _, n := range []string{"task.md", "c1.patch"} {
		if err := os.Remove(filepath.Join(prev.RunDir, n)); err != nil {
			t.Fatal(err)
		}
	}

	ex := &selectExec{answer: judgeOnlyA}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sel-gone"))
	if err == nil || !strings.Contains(err.Error(), "no task text") {
		t.Fatalf("без task.md и --spec — прежняя ошибка об отсутствии текста задачи, получили %v", err)
	}
	if ex.judgeCalls != 0 {
		t.Fatalf("судья не вызывается без текста задачи")
	}

	spec := selectSpec(repoDir, "cs-sel-gone")
	spec.TaskPrompt = uxTaskPrompt
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("кандидат без c1.patch пропускается, как раньше: %v", err)
	}
	if ex.judgeCalls != 1 || rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали вызов судьи по кандидату 2 и READY_FOR_REVIEW: judge=%d status=%s", ex.judgeCalls, rep.Status)
	}
	if calc := gitShow(t, repoDir, "fibe/cs-sel-gone:calc.go"); !strings.Contains(calc, contractLine) {
		t.Fatalf("ветка должна содержать патч кандидата 2:\n%s", calc)
	}
}
