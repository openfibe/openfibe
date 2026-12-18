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

// assertSaveSentinel проверяет, что сбой сохранения распознаётся через errors.Is,
// а текст ошибки по-прежнему называет сбой сохранения.
func assertSaveSentinel(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("сбой сохранения должен распознаваться через errors.Is(err, ErrSaveArtifacts), получили %v", err)
	}
	if !strings.Contains(err.Error(), saveErrText+": ") {
		t.Fatalf("текст ошибки должен остаться вида %q, получили %v", saveErrText+": <причина>", err)
	}
}

func TestErrSaveArtifactsText(t *testing.T) {
	if ErrSaveArtifacts == nil || ErrSaveArtifacts.Error() != saveErrText {
		t.Fatalf("ErrSaveArtifacts должен иметь текст %q, получили %v", saveErrText, ErrSaveArtifacts)
	}
}

// fibe run: судья недоступен, report.json не записался — ошибка распознаётся как сбой сохранения.
func TestRunTaskJudgeUnavailableSaveFailureIsSentinel(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "ss-ju"
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			breakReportJSON(t, runDirOf(repoDir, taskID))
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	assertSaveSentinel(t, err)
	if rep == nil || rep.Status != StatusJudgeUnavailable || rep.PaidCalls != 1 {
		t.Fatalf("ожидали отчёт JUDGE_UNAVAILABLE с учтённым вызовом судьи, получили %+v", rep)
	}
}

// fibe run: прерывание и сбой записи — и отмена контекста, и сбой сохранения распознаются.
func TestRunTaskInterruptedSaveFailureIsSentinel(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "ss-int"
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
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, uxSpec(repoDir, taskID))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка должна распознаваться как отмена контекста, получили %v", err)
	}
	assertSaveSentinel(t, err)
	if rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("ожидали отчёт INTERRUPTED, получили %+v", rep)
	}
}

// fibe run: ошибка шага (ветка уже существует) и сбой записи — видны обе, сбой сохранения распознаётся.
func TestRunTaskStepErrorSaveFailureIsSentinel(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "ss-br"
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
	_, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	assertSaveSentinel(t, err)
	if !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("исходная ошибка сборки ветки не должна теряться, получили %v", err)
	}
}

// fibe run: ошибка шага при удавшейся записи — не сбой сохранения.
func TestRunTaskStepErrorWithoutSaveFailureIsNotSentinel(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "ss-br-ok"
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			cmd := exec.Command("git", "branch", "fibe/"+taskID)
			cmd.Dir = repoDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("git branch: %v\n%s", err, out)
			}
			return judgeAnswer("winner", "B"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	_, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("ожидали ошибку сборки ветки, получили %v", err)
	}
	if errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("при удавшейся записи ошибка не должна распознаваться как сбой сохранения: %v", err)
	}
	if strings.Contains(err.Error(), saveErrText) {
		t.Fatalf("при удавшейся записи текст ошибки не должен называть сбой сохранения: %v", err)
	}
}

// fibe run: каталог прогона нельзя создать (на его месте файл) — тоже сбой сохранения.
func TestRunTaskRunDirUnavailableIsSentinel(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "ss-dir"
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			runDir := runDirOf(repoDir, taskID)
			if err := os.RemoveAll(runDir); err != nil {
				t.Errorf("удаление каталога прогона: %v", err)
			}
			if err := os.WriteFile(runDir, []byte("x"), 0o644); err != nil {
				t.Errorf("файл на месте каталога прогона: %v", err)
			}
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	assertSaveSentinel(t, err)
	if rep == nil || rep.Status != StatusJudgeUnavailable || rep.PaidCalls != 1 {
		t.Fatalf("ожидали отчёт JUDGE_UNAVAILABLE с учтённым вызовом судьи, получили %+v", rep)
	}
}

// fibe select: прерывание до ответа судьи и сбой записи — и отмена, и сбой сохранения распознаются.
func TestSelectTaskInterruptedSaveFailureIsSentinel(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "ss-sel-int"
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
	rep, err := NewEngine(ex, uxProber()).SelectTask(ctx, selectSpec(repoDir, taskID))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка должна распознаваться как отмена контекста, получили %v", err)
	}
	assertSaveSentinel(t, err)
	if rep == nil || rep.Status != StatusJudgeUnavailable || rep.PaidCalls != prev.PaidCalls+1 {
		t.Fatalf("ожидали отчёт JUDGE_UNAVAILABLE с учтённым вызовом судьи, получили %+v", rep)
	}
}

// fibe select: прерывание до ответа судьи при удавшейся записи — не сбой сохранения,
// событие завершения несёт причину отказа, а не текст сбоя сохранения.
func TestSelectTaskInterruptedWithoutSaveFailureIsNotSentinel(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "ss-sel-int-ok"
	prev := runJudgeUnavailable(t, repoDir, taskID)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if !isJudgeCall(req) {
			return executor.ExecResult{ExitCode: 0}, nil
		}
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
	if errors.Is(err, ErrSaveArtifacts) || strings.Contains(err.Error(), saveErrText) {
		t.Fatalf("при удавшейся записи ошибка не должна называть сбой сохранения: %v", err)
	}
	if rep == nil || rep.Status != StatusJudgeUnavailable || rep.PaidCalls != prev.PaidCalls+1 {
		t.Fatalf("ожидали отчёт JUDGE_UNAVAILABLE с учтённым вызовом судьи, получили %+v", rep)
	}
	if len(rec.events) == 0 {
		t.Fatalf("нет ни одного события прогресса")
	}
	last := rec.events[len(rec.events)-1]
	if last.Kind != EventTaskDone || last.Status != StatusJudgeUnavailable {
		t.Fatalf("последним должно быть task_done со статусом %s, получили kind=%s status=%s", StatusJudgeUnavailable, last.Kind, last.Status)
	}
	if strings.Contains(last.Reason, saveErrText) {
		t.Fatalf("при удавшейся записи task_done не должен называть сбой сохранения, получили %q", last.Reason)
	}
	if m := readReportMap(t, prev.RunDir); m["paid_calls"] != float64(prev.PaidCalls+1) {
		t.Fatalf("report.json должен учитывать вызов судьи: paid_calls=%v", m["paid_calls"])
	}
}

// fibe select: некорректный ответ судьи при удавшейся записи — не сбой сохранения.
func TestSelectTaskMalformedAnswerWithoutSaveFailureIsNotSentinel(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "ss-sel-bad-ok"
	runJudgeUnavailable(t, repoDir, taskID)
	ex := &selectExec{answer: func() executor.ExecResult {
		return executor.ExecResult{ExitCode: 0, ResultText: "это не JSON"}
	}}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, taskID))
	if err == nil {
		t.Fatalf("некорректный ответ судьи должен вернуть ошибку")
	}
	if errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("при удавшейся записи ошибка не должна распознаваться как сбой сохранения: %v", err)
	}
	if rep == nil || rep.Status != StatusNeedsHuman {
		t.Fatalf("ожидали отчёт NEEDS_HUMAN, получили %+v", rep)
	}
}

// В исходниках пакета saveArtifacts и saveSelectArtifacts не вызываются напрямую:
// вне комментариев их имена со скобкой встречаются только в объявлениях
// (в saveJoin функции передаются значением). Ловит и вызов без присваивания.
func TestSaveFunctionsAreNotCalledDirectly(t *testing.T) {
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
			code := line
			if idx := strings.Index(code, "//"); idx >= 0 {
				code = code[:idx]
			}
			for _, name := range []string{"saveArtifacts(", "saveSelectArtifacts("} {
				if !strings.Contains(code, name) {
					continue
				}
				if strings.HasPrefix(strings.TrimSpace(code), "func "+name) {
					continue
				}
				t.Errorf("%s:%d: прямой вызов %s — сохранять только через saveJoin: %s", f, i+1, strings.TrimSuffix(name, "("), strings.TrimSpace(line))
			}
		}
	}
	if checked == 0 {
		t.Fatalf("не найдено исходников пакета для проверки")
	}
}
