package run

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Тесты change'а fix-patch-cleanup: при сбое записи файла, который читает fibe select,
// на его месте не остаётся прежнего содержимого.

const (
	staleMarker   = "STALE-FROM-PREVIOUS-RUN"
	staleTaskText = "СТАРАЯ ЗАДАЧА прошлого прогона"
	// Строки, по которым различаются патчи кандидатов demo-репозитория (см. writeFix).
	surgicalLine = "func Add(a, b int) int { return a + b }"
	contractLine = "Add складывает два числа"
	repairLine   = "исправлено repair(1)"
)

// skipIfRoot пропускает тесты на правах доступа: суперпользователь пишет в файл 0o444.
func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("тест на правах доступа не работает под суперпользователем")
	}
}

// plantStale кладёт по пути файл «прошлого прогона», который нельзя перезаписать (0o444),
// но можно удалить (каталог доступен для записи).
func plantStale(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Errorf("каталог для %s: %v", path, err)
		return
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Errorf("запись %s: %v", path, err)
		return
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Errorf("chmod %s: %v", path, err)
	}
}

func assertAbsent(t *testing.T, runDir, name string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(runDir, name)); !os.IsNotExist(err) {
		t.Fatalf("%s не должен оставаться в каталоге прогона после сбоя записи (Lstat: %v)", name, err)
	}
}

func assertCleanupSaveError(t *testing.T, err error, names ...string) {
	t.Helper()
	if !errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("ожидали сбой сохранения артефактов, получили %v", err)
	}
	for _, name := range names {
		assertNamesFile(t, err, name)
	}
}

// repairCleanupRun: первый судья — all_incomplete, repair(1) зелёный; во время вызова судьи
// repair-кандидата block портит каталог прогона, судья отвечает отказом (JUDGE_UNAVAILABLE).
func repairCleanupRun(t *testing.T, taskID string, block func(runDir string)) (*RunReport, error, string, string) {
	t.Helper()
	repoDir := initDemoRepo(t)
	runDir := runDirOf(repoDir, taskID)
	var judgeCalls int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			block(runDir)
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
	if rep == nil || rep.Status != StatusJudgeUnavailable || rep.Repair == nil || !rep.Repair.GatePassed {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE с зелёным repair, получили rep=%+v err=%v", rep, err)
	}
	return rep, err, runDir, repoDir
}

// judgeOnlyA — ответ судьи winner=A с единственной группой кандидатов.
func judgeOnlyA() executor.ExecResult {
	raw, _ := json.Marshal(map[string]any{
		"verdict":    "winner",
		"winner":     "A",
		"candidates": []map[string]any{{"id": "A", "status": "complete", "defects": []string{}}},
		"summary":    "вердикт",
	})
	return executor.ExecResult{StructuredOutput: raw}
}

func paidCallsOnDisk(t *testing.T, runDir string) float64 {
	t.Helper()
	v, _ := readReportMap(t, runDir)["paid_calls"].(float64)
	return v
}

// --- кандидаты роя ---

// Старый c1.patch прошлого прогона не перезаписался: файла нет, report.json записан,
// ошибка называет сбой сохранения и c1.patch.
func TestRunTaskRemovesStalePatchOnWriteFailure(t *testing.T) {
	skipIfRoot(t)
	rep, err, runDir := partialSaveRun(t, "cl-patch",
		func(runDir string) { plantStale(t, filepath.Join(runDir, "c1.patch"), staleMarker) },
		func() executor.ExecResult { return judgeAnswer("winner", "B") })
	assertCleanupSaveError(t, err, "c1.patch")
	if rep == nil || rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали отчёт READY_FOR_REVIEW, получили %+v", rep)
	}
	assertAbsent(t, runDir, "c1.patch")
	assertRegularFiles(t, runDir, "report.json", "c1.gate.log", "c2.patch", "c3.patch")
	if m := readReportMap(t, runDir); m["status"] != string(StatusReadyForReview) {
		t.Fatalf("report.json должен нести итоговый статус, получили %v", m["status"])
	}
}

// Старый c2.gate.log не перезаписался: файла нет, c2.patch несёт патч этого прогона,
// ошибка называет сбой сохранения и c2.gate.log.
func TestRunTaskRemovesStaleGateLogOnWriteFailure(t *testing.T) {
	skipIfRoot(t)
	_, err, runDir := partialSaveRun(t, "cl-log",
		func(runDir string) { plantStale(t, filepath.Join(runDir, "c2.gate.log"), staleMarker) },
		func() executor.ExecResult { return judgeAnswer("winner", "B") })
	assertCleanupSaveError(t, err, "c2.gate.log")
	assertAbsent(t, runDir, "c2.gate.log")
	if got := readFile(t, filepath.Join(runDir, "c2.patch")); !strings.Contains(got, contractLine) {
		t.Fatalf("c2.patch должен нести патч кандидата этого прогона, получили %q", got)
	}
	assertRegularFiles(t, runDir, "report.json")
}

// Удалить не удалось (непустой каталог на месте файла): каталог и его содержимое на месте,
// report.json записан, имя файла встречается в ошибке ровно один раз — сбой удаления не присоединён.
func TestRunTaskCleanupFailureIsNotReported(t *testing.T) {
	_, err, runDir := partialSaveRun(t, "cl-dir",
		func(runDir string) { blockFile(t, filepath.Join(runDir, "c1.patch")) },
		func() executor.ExecResult { return judgeAnswer("winner", "B") })
	assertCleanupSaveError(t, err, "c1.patch")
	if n := strings.Count(err.Error(), "c1.patch"); n != 1 {
		t.Fatalf("имя c1.patch должно встречаться в ошибке ровно один раз (сбой удаления не присоединяется), получили %d: %v", n, err)
	}
	info, sErr := os.Stat(filepath.Join(runDir, "c1.patch"))
	if sErr != nil || !info.IsDir() {
		t.Fatalf("каталог на месте c1.patch должен остаться (Stat: %v)", sErr)
	}
	if got := readFile(t, filepath.Join(runDir, "c1.patch", "keep")); got != "x" {
		t.Fatalf("содержимое каталога на месте c1.patch должно остаться, получили %q", got)
	}
	assertRegularFiles(t, runDir, "report.json", "c2.patch", "c3.patch")
}

// Повторный выбор после не записавшегося c1.patch: судья получает только патчи кандидатов 2 и 3,
// содержимое прошлого прогона ему не передаётся, ветка собрана из патча выбранного кандидата.
func TestSelectTaskDoesNotJudgeStalePatch(t *testing.T) {
	t.Parallel()
	skipIfRoot(t)
	const taskID = "cl-sel"
	repoDir := initDemoRepo(t)
	runDir := runDirOf(repoDir, taskID)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			plantStale(t, filepath.Join(runDir, "c1.patch"), staleMarker)
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	spec := uxSpec(repoDir, taskID)
	spec.N = 3
	prev, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	assertCleanupSaveError(t, err, "c1.patch")
	if prev == nil || prev.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE, получили %+v", prev)
	}

	sel := &selectExec{answer: judgeOnlyA}
	rep, sErr := NewEngine(sel, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, taskID))
	if sErr != nil {
		t.Fatalf("SelectTask: %v", sErr)
	}
	if sel.judgeCalls != 1 {
		t.Fatalf("ожидали один вызов судьи, получили %d", sel.judgeCalls)
	}
	prompt := sel.prompt()
	if strings.Contains(prompt, staleMarker) {
		t.Fatalf("судья не должен получать содержимое файла прошлого прогона")
	}
	if strings.Contains(prompt, surgicalLine) {
		t.Fatalf("патч кандидата 1 не сохранён и не должен попадать к судье")
	}
	if !strings.Contains(prompt, contractLine) {
		t.Fatalf("судья должен получить патчи кандидатов 2 и 3")
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW, получили %s (error=%q)", rep.Status, rep.Error)
	}
	if got := gitShow(t, repoDir, "fibe/"+taskID+":calc.go"); !strings.Contains(got, contractLine) {
		t.Fatalf("ветка должна содержать патч выбранного кандидата, calc.go:\n%s", got)
	}
}

// --- repair-кандидат ---

// Не записался repair1.patch: сбой сохранения с именем файла; report.json, файлы кандидатов роя
// и repair1.gate.log на диске.
func TestRunTaskRepairPatchWriteFailureIsSaveError(t *testing.T) {
	rep, err, runDir, _ := repairCleanupRun(t, "cl-rep-patch",
		func(runDir string) { blockFile(t, filepath.Join(runDir, "repair1.patch")) })
	assertCleanupSaveError(t, err, "repair1.patch")
	assertRegularFiles(t, runDir, "report.json", "c1.patch", "c1.gate.log", "c2.patch", "c2.gate.log", "repair1.gate.log")
	m := readReportMap(t, runDir)
	if m["status"] != string(StatusJudgeUnavailable) || m["paid_calls"] != float64(rep.PaidCalls) {
		t.Fatalf("report.json должен нести итоговый статус и paid_calls: status=%v paid_calls=%v (в отчёте %d)", m["status"], m["paid_calls"], rep.PaidCalls)
	}
}

// Не записался repair1.gate.log: сбой сохранения с именем файла; report.json и repair1.patch на диске.
func TestRunTaskRepairGateLogWriteFailureIsSaveError(t *testing.T) {
	_, err, runDir, _ := repairCleanupRun(t, "cl-rep-log",
		func(runDir string) { blockFile(t, filepath.Join(runDir, "repair1.gate.log")) })
	assertCleanupSaveError(t, err, "repair1.gate.log")
	assertRegularFiles(t, runDir, "report.json", "repair1.patch")
	if got := readFile(t, filepath.Join(runDir, "repair1.patch")); !strings.Contains(got, repairLine) {
		t.Fatalf("repair1.patch должен нести патч repair-кандидата, получили %q", got)
	}
}

// Старые repair1.patch и repair1.gate.log не перезаписались: обоих файлов нет, ошибка называет оба.
func TestRunTaskRemovesStaleRepairFilesOnWriteFailure(t *testing.T) {
	skipIfRoot(t)
	_, err, runDir, _ := repairCleanupRun(t, "cl-rep-stale", func(runDir string) {
		plantStale(t, filepath.Join(runDir, "repair1.patch"), staleMarker)
		plantStale(t, filepath.Join(runDir, "repair1.gate.log"), staleMarker)
	})
	assertCleanupSaveError(t, err, "repair1.patch", "repair1.gate.log")
	assertAbsent(t, runDir, "repair1.patch")
	assertAbsent(t, runDir, "repair1.gate.log")
	assertRegularFiles(t, runDir, "report.json")
}

// Запись удалась: файлы кандидатов роя и repair-кандидата на диске с данными этого прогона.
func TestRunTaskSuccessfulSaveKeepsCandidateFiles(t *testing.T) {
	_, err, runDir, _ := repairCleanupRun(t, "cl-ok", func(string) {})
	if err != nil {
		t.Fatalf("при удавшейся записи ошибки быть не должно: %v", err)
	}
	assertRegularFiles(t, runDir, "report.json", "c1.patch", "c1.gate.log", "c2.patch", "c2.gate.log", "repair1.patch", "repair1.gate.log")
	if got := readFile(t, filepath.Join(runDir, "c1.patch")); !strings.Contains(got, surgicalLine) {
		t.Fatalf("c1.patch должен нести патч кандидата 1, получили %q", got)
	}
	if got := readFile(t, filepath.Join(runDir, "c2.patch")); !strings.Contains(got, contractLine) {
		t.Fatalf("c2.patch должен нести патч кандидата 2, получили %q", got)
	}
	if got := readFile(t, filepath.Join(runDir, "repair1.patch")); !strings.Contains(got, repairLine) {
		t.Fatalf("repair1.patch должен нести патч repair-кандидата, получили %q", got)
	}
}

// Повторный выбор после не записавшегося repair1.patch: ошибка с упоминанием repair
// до вызова судьи, paid_calls на диске прежний.
func TestSelectTaskRejectsStaleRepairPatch(t *testing.T) {
	skipIfRoot(t)
	const taskID = "cl-rep-sel"
	_, _, runDir, repoDir := repairCleanupRun(t, taskID,
		func(runDir string) { plantStale(t, filepath.Join(runDir, "repair1.patch"), staleMarker) })
	before := paidCallsOnDisk(t, runDir)

	sel := &selectExec{answer: judgeOnlyA}
	_, err := NewEngine(sel, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, taskID))
	if err == nil || !strings.Contains(err.Error(), "repair") {
		t.Fatalf("ожидали ошибку с упоминанием repair, получили %v", err)
	}
	if sel.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться: файл прошлого прогона — не патч repair-кандидата")
	}
	if after := paidCallsOnDisk(t, runDir); after != before {
		t.Fatalf("paid_calls не должен меняться: было %v, стало %v", before, after)
	}
}

// --- task.md ---

// taskStaleRun запускает прогон из двух кандидатов в каталоге, где уже лежит task.md
// прошлого прогона (0o444); судья отвечает answer.
func taskStaleRun(t *testing.T, taskID string, answer func() executor.ExecResult) (*RunReport, error, string, string) {
	t.Helper()
	repoDir := initDemoRepo(t)
	runDir := runDirOf(repoDir, taskID)
	plantStale(t, filepath.Join(runDir, "task.md"), staleTaskText)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return answer(), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	return rep, err, runDir, repoDir
}

// Старый task.md не перезаписался: файла нет, статус и ошибка прогона — как при удавшейся записи.
func TestRunTaskRemovesStaleTaskFile(t *testing.T) {
	skipIfRoot(t)
	rep, err, runDir, _ := taskStaleRun(t, "cl-task", func() executor.ExecResult { return judgeAnswer("winner", "B") })
	if err != nil {
		t.Fatalf("сбой записи task.md не должен быть ошибкой прогона: %v", err)
	}
	if rep == nil || rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW, получили %+v", rep)
	}
	assertAbsent(t, runDir, "task.md")
	assertRegularFiles(t, runDir, "report.json", "c1.patch", "c1.gate.log", "c2.patch", "c2.gate.log")
}

// Повторный выбор после не записавшегося task.md: без --spec — отказ до вызова судьи,
// paid_calls прежний; с --spec судья получает текст из него.
func TestSelectTaskDoesNotUseStaleTaskFile(t *testing.T) {
	skipIfRoot(t)
	const taskID = "cl-task-sel"
	prev, err, runDir, repoDir := taskStaleRun(t, taskID, func() executor.ExecResult { return rateLimited(rateLimitText) })
	if err != nil || prev == nil || prev.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE без ошибки, получили rep=%+v err=%v", prev, err)
	}
	before := paidCallsOnDisk(t, runDir)

	sel := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
	_, sErr := NewEngine(sel, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, taskID))
	if sErr == nil || !strings.Contains(sErr.Error(), "no task text") {
		t.Fatalf("без --spec и без task.md ожидали ошибку об отсутствии текста задачи, получили %v", sErr)
	}
	if sel.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться с текстом задачи прошлого прогона")
	}
	if after := paidCallsOnDisk(t, runDir); after != before {
		t.Fatalf("paid_calls не должен меняться: было %v, стало %v", before, after)
	}

	const override = "Текст задачи из --spec"
	withSpec := selectSpec(repoDir, taskID)
	withSpec.TaskPrompt = override
	rep, sErr := NewEngine(sel, uxProber()).SelectTask(context.Background(), withSpec)
	if sErr != nil {
		t.Fatalf("SelectTask с --spec: %v", sErr)
	}
	if sel.judgeCalls != 1 {
		t.Fatalf("с --spec ожидали один вызов судьи, получили %d", sel.judgeCalls)
	}
	if p := sel.prompt(); !strings.Contains(p, override) || strings.Contains(p, staleTaskText) {
		t.Fatalf("судья должен получить текст задачи из --spec и не получить текст прошлого прогона")
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW, получили %s (error=%q)", rep.Status, rep.Error)
	}
}

// --- каталог прогона при старте не очищается ---

// Прогон с --id прошлого прогона, упавший на предполётной проверке, не трогает его артефакты.
func TestRunTaskPreflightFailureKeepsPreviousRunFiles(t *testing.T) {
	t.Parallel()
	const taskID = "cl-keep-pre"
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, taskID)
	names := []string{"report.json", "task.md", "c1.patch", "c1.gate.log", "c2.patch", "c2.gate.log"}
	before := map[string]string{}
	for _, name := range names {
		before[name] = readFile(t, filepath.Join(prev.RunDir, name))
	}

	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		t.Errorf("исполнитель не должен вызываться: прогон обязан упасть на предполётной проверке")
		return executor.ExecResult{}, nil
	}}
	spec := uxSpec(repoDir, taskID)
	spec.GateCmd = "true" // гейт зелёный на базе — для RED → GREEN это ошибка предполётной проверки
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err == nil || rep != nil {
		t.Fatalf("ожидали ошибку предполётной проверки без отчёта, получили rep=%+v err=%v", rep, err)
	}
	for _, name := range names {
		if got := readFile(t, filepath.Join(prev.RunDir, name)); got != before[name] {
			t.Fatalf("%s прошлого прогона должен остаться без изменений", name)
		}
	}
}

// Файл прошлого прогона, которого в новом прогоне нет (c3.patch при двух кандидатах), остаётся;
// report.json перечисляет только кандидатов нового прогона.
func TestRunTaskKeepsPreviousRunFilesItDoesNotWrite(t *testing.T) {
	t.Parallel()
	const taskID = "cl-keep-extra"
	repoDir := initDemoRepo(t)
	unavailable := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	first := uxSpec(repoDir, taskID)
	first.N = 3
	prev, err := NewEngine(unavailable, uxProber()).RunTask(context.Background(), first)
	if err != nil || prev == nil || prev.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE без ошибки, получили rep=%+v err=%v", prev, err)
	}
	c3Before := readFile(t, filepath.Join(prev.RunDir, "c3.patch"))
	if strings.TrimSpace(c3Before) == "" {
		t.Fatalf("подготовка: c3.patch прошлого прогона пуст")
	}

	winner := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("winner", "B"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(winner, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	if err != nil || rep == nil || rep.Status != StatusReadyForReview {
		t.Fatalf("второй прогон: ожидали READY_FOR_REVIEW без ошибки, получили rep=%+v err=%v", rep, err)
	}
	if got := readFile(t, filepath.Join(rep.RunDir, "c3.patch")); got != c3Before {
		t.Fatalf("c3.patch прошлого прогона должен остаться без изменений")
	}
	cands, _ := readReportMap(t, rep.RunDir)["candidates"].([]any)
	if len(cands) != 2 {
		t.Fatalf("report.json должен перечислять двух кандидатов нового прогона, получили %d", len(cands))
	}
}
