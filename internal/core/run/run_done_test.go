package run

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// fix-select-cli: ошибка repair(1) и эскалации не порождает итог кандидата с нулевым номером.
func TestRunTaskRepairAndEscalateErrorsNoZeroCandidateDone(t *testing.T) {
	repoDir := initDemoRepo(t)
	var localCalls int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("all_incomplete", ""), nil
		}
		if isLocalCall(req) {
			// Кандидаты роя (2) ничего не чинят — гейт красный; третий локальный вызов — repair(1).
			if atomic.AddInt32(&localCalls, 1) > 2 {
				return executor.ExecResult{}, errors.New("запуск агента: обрыв соединения")
			}
			return executor.ExecResult{ExitCode: 0}, nil
		}
		return executor.ExecResult{}, errors.New("запуск платного агента: нет бинарника")
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "done-err")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err == nil {
		t.Fatalf("ошибка эскалации должна возвращаться из RunTask")
	}
	if rep == nil || !strings.Contains(rep.RepairError, "обрыв соединения") {
		t.Fatalf("repair_error должен содержать ошибку repair(1): %+v", rep)
	}
	m := readReportMap(t, rep.RunDir)
	if s, _ := m["repair_error"].(string); !strings.Contains(s, "обрыв соединения") {
		t.Fatalf("report.json: repair_error=%v", m["repair_error"])
	}
	if atomic.LoadInt32(&localCalls) < 3 {
		t.Fatalf("repair(1) должен был запуститься: локальных вызовов %d", localCalls)
	}
	for _, ev := range rec.events {
		if ev.Kind == EventCandidateDone && (ev.Index == 0 || ev.Lens == "") {
			t.Fatalf("итог кандидата с нулевым номером или пустым ракурсом: %+v", ev)
		}
	}
	last := rec.events[len(rec.events)-1]
	if last.Kind != EventTaskDone || !strings.Contains(last.Reason, "нет бинарника") {
		t.Fatalf("последним должно быть завершение задачи с текстом ошибки, получили %+v", last)
	}
}
