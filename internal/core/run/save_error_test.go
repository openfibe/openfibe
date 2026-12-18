package run

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

const saveErrText = "save run artifacts"

// breakReportJSON делает запись report.json невозможной: на его месте оказывается непустой каталог.
// Остальные файлы каталога прогона по-прежнему записываются.
func breakReportJSON(t *testing.T, runDir string) {
	t.Helper()
	target := filepath.Join(runDir, "report.json")
	if err := os.RemoveAll(target); err != nil {
		t.Errorf("удаление report.json: %v", err)
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Errorf("каталог на месте report.json: %v", err)
	}
	if err := os.WriteFile(filepath.Join(target, "keep"), []byte("x"), 0o644); err != nil {
		t.Errorf("файл в каталоге report.json: %v", err)
	}
}

func runDirOf(repoDir, taskID string) string {
	return filepath.Join(repoDir, ".fibe", "runs", taskID)
}

// assertLastTaskDone проверяет, что прогресс завершился событием task_done с нужным статусом
// и текстом, упоминающим сбой сохранения.
func assertLastTaskDone(t *testing.T, events []Event, status Status) {
	t.Helper()
	if len(events) == 0 {
		t.Fatalf("нет ни одного события прогресса")
	}
	last := events[len(events)-1]
	if last.Kind != EventTaskDone || last.Status != status {
		t.Fatalf("последним должно быть task_done со статусом %s, получили kind=%s status=%s", status, last.Kind, last.Status)
	}
	if !strings.Contains(last.Reason, saveErrText) {
		t.Fatalf("task_done должен нести текст возвращённой ошибки со сбоем сохранения, получили %q", last.Reason)
	}
}

func assertSaveError(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), saveErrText) {
		t.Fatalf("ошибка должна называть сбой сохранения (%q), получили %v", saveErrText, err)
	}
}

// fibe run: судья недоступен, а report.json не записался — штатный исход становится ошибкой.
func TestRunTaskJudgeUnavailableReportsSaveFailure(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "se-ju"
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			breakReportJSON(t, runDirOf(repoDir, taskID))
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, taskID)
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	assertSaveError(t, err)
	if rep == nil || rep.Status != StatusJudgeUnavailable {
		t.Fatalf("статус возвращённого отчёта должен остаться %s, получили %+v", StatusJudgeUnavailable, rep)
	}
	if rep.PaidCalls != 1 || !strings.Contains(rep.JudgeUnavailable, "weekly limit") {
		t.Fatalf("отчёт должен учитывать вызов судьи и причину отказа: paid=%d judge_unavailable=%q", rep.PaidCalls, rep.JudgeUnavailable)
	}
	assertLastTaskDone(t, rec.events, StatusJudgeUnavailable)
}

// fibe run: прерывание на шаге судьи и сбой записи — ошибка остаётся отменой и называет сбой сохранения.
func TestRunTaskInterruptedReportsSaveFailure(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "se-int"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			breakReportJSON(t, runDirOf(repoDir, taskID))
			cancel()
			return waitCanceled(ctx)
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, taskID)
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, spec)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка должна распознаваться как отмена контекста, получили %v", err)
	}
	assertSaveError(t, err)
	if rep == nil || rep.Status != StatusInterrupted || rep.PaidCalls != 1 {
		t.Fatalf("ожидали отчёт INTERRUPTED с учтённым вызовом судьи, получили %+v", rep)
	}
	assertLastTaskDone(t, rec.events, StatusInterrupted)
}

// fibe run: шаг после создания отчёта упал (ветка уже существует) и запись не удалась — видны обе ошибки.
func TestRunTaskStepErrorReportsSaveFailure(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "se-br"
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			cmd := exec.Command("git", "branch", "fibe/"+taskID)
			cmd.Dir = repoDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("git branch: %v\n%s", err, out)
			}
			breakReportJSON(t, runDirOf(repoDir, taskID))
			return judgeAnswer("winner", "B"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, taskID)
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	assertSaveError(t, err)
	if !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("исходная ошибка сборки ветки не должна теряться, получили %v", err)
	}
	if rep == nil || rep.PaidCalls != 1 {
		t.Fatalf("ожидали отчёт с учтённым вызовом судьи, получили %+v", rep)
	}
	assertLastTaskDone(t, rec.events, rep.Status)
}

// fibe select: некорректный ответ судьи и сбой записи — обе ошибки, статус NEEDS_HUMAN.
func TestSelectTaskMalformedAnswerReportsSaveFailure(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "se-sel-bad"
	prev := runJudgeUnavailable(t, repoDir, taskID)

	// Эталон исходной ошибки: тот же ответ судьи без сбоя записи на отдельном прогоне.
	refRepo := initDemoRepo(t)
	runJudgeUnavailable(t, refRepo, taskID)
	malformed := func() executor.ExecResult { return executor.ExecResult{ExitCode: 0, ResultText: "это не JSON"} }
	_, refErr := NewEngine(&selectExec{answer: malformed}, uxProber()).SelectTask(context.Background(), selectSpec(refRepo, taskID))
	if refErr == nil {
		t.Fatalf("эталонный fibe select с некорректным ответом судьи должен вернуть ошибку")
	}

	ex := &selectExec{answer: func() executor.ExecResult {
		breakReportJSON(t, prev.RunDir)
		return malformed()
	}}
	rec := &eventRecorder{}
	spec := selectSpec(repoDir, taskID)
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec)
	assertSaveError(t, err)
	if !strings.Contains(err.Error(), refErr.Error()) {
		t.Fatalf("исходная ошибка (%v) не должна теряться, получили %v", refErr, err)
	}
	if rep == nil || rep.Status != StatusNeedsHuman || rep.PaidCalls != prev.PaidCalls+1 {
		t.Fatalf("ожидали отчёт NEEDS_HUMAN с учтённым вызовом судьи, получили %+v", rep)
	}
	assertLastTaskDone(t, rec.events, StatusNeedsHuman)
}

// fibe select: прерывание до ответа судьи и сбой записи — ошибка остаётся отменой и называет сбой сохранения.
func TestSelectTaskInterruptedReportsSaveFailure(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "se-sel-int"
	prev := runJudgeUnavailable(t, repoDir, taskID)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if !isJudgeCall(req) {
			return executor.ExecResult{ExitCode: 0}, nil
		}
		breakReportJSON(t, prev.RunDir)
		cancel()
		<-ctx.Done()
		return executor.ExecResult{}, ctx.Err()
	}}
	rec := &eventRecorder{}
	spec := selectSpec(repoDir, taskID)
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).SelectTask(ctx, spec)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка должна распознаваться как отмена контекста, получили %v", err)
	}
	assertSaveError(t, err)
	if rep == nil || rep.Status != StatusJudgeUnavailable || rep.PaidCalls != prev.PaidCalls+1 {
		t.Fatalf("ожидали отчёт JUDGE_UNAVAILABLE с учтённым вызовом судьи, получили %+v", rep)
	}
	assertLastTaskDone(t, rec.events, StatusJudgeUnavailable)
}

// fibe select: судья снова недоступен и запись не удалась — ошибка сохранения и событие завершения.
func TestSelectTaskStillUnavailableReportsSaveFailure(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "se-sel-ju"
	prev := runJudgeUnavailable(t, repoDir, taskID)

	ex := &selectExec{answer: func() executor.ExecResult {
		breakReportJSON(t, prev.RunDir)
		return rateLimited(rateLimitText)
	}}
	rec := &eventRecorder{}
	spec := selectSpec(repoDir, taskID)
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec)
	assertSaveError(t, err)
	if rep == nil || rep.Status != StatusJudgeUnavailable || rep.PaidCalls != prev.PaidCalls+1 {
		t.Fatalf("ожидали отчёт JUDGE_UNAVAILABLE с учтённым вызовом судьи, получили %+v", rep)
	}
	assertLastTaskDone(t, rec.events, StatusJudgeUnavailable)
}

// Ни один путь завершения не проглатывает результат сохранения отчёта:
// в исходниках пакета не остаётся отброшенных вызовов saveArtifacts и saveSelectArtifacts.
func TestNoSwallowedSaveErrorsInSources(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, rErr := os.ReadFile(f)
		if rErr != nil {
			t.Fatal(rErr)
		}
		checked++
		for i, line := range strings.Split(string(data), "\n") {
			compact := strings.Join(strings.Fields(line), "")
			if strings.HasPrefix(compact, "_=saveArtifacts(") || strings.HasPrefix(compact, "_=saveSelectArtifacts(") {
				t.Errorf("%s:%d: результат сохранения отчёта отброшен: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if checked == 0 {
		t.Fatalf("не найдено исходников пакета для проверки")
	}
}
