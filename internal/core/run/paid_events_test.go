package run

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// add-gui 5.6, спека chat-swarm «Ход прогона в диалоге»: карточка показывает число
// платных вызовов по ходу прогона. Событие paid_call несёт итог задачи вместе с планировщиком.

func paidTotals(rec *eventRecorder) []int {
	var out []int
	for _, ev := range rec.events {
		if ev.Kind == EventPaidCall {
			out = append(out, ev.PaidCalls)
		}
	}
	return out
}

func TestPaidCallEventsDo(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plInvalid(), plAnswer(plPlan()))}
	rec := &eventRecorder{}
	spec := plDoSpec(repoDir, "d-paid")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	want := []int{1, 2, 3} // две попытки планировщика и судья
	if got := paidTotals(rec); !slices.Equal(got, want) || rep.PlanPaidCalls+rep.PaidCalls != 3 {
		t.Fatalf("события %v, отчёт plan=%d run=%d", got, rep.PlanPaidCalls, rep.PaidCalls)
	}
}

func TestPaidCallEventsEscalate(t *testing.T) {
	repoDir := initDemoRepo(t)
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Mode == executor.ModeReadOnly && req.Profile.Lane == config.LaneFree {
			return executor.ExecResult{ResultText: "замечаний нет"}, nil
		}
		if req.Mode == executor.ModeImplement && req.Profile.Lane == config.LanePaid {
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
			return executor.ExecResult{ExitCode: 0}, nil
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "paid-esc")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(exec, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Escalation == nil {
		t.Fatalf("RunTask: %v", err)
	}
	got := paidTotals(rec)
	if len(got) != rep.PaidCalls || len(got) == 0 || got[len(got)-1] != rep.PaidCalls {
		t.Fatalf("события %v, отчёт %d", got, rep.PaidCalls)
	}
	for i, n := range got {
		if n != i+1 {
			t.Fatalf("итоги идут по одному: %v", got)
		}
	}
}

// fibe select продолжает счёт прогона.
func TestPaidCallEventsSelect(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "paid-sel")
	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
	rec := &eventRecorder{}
	spec := selectSpec(repoDir, "paid-sel")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if got := paidTotals(rec); !slices.Equal(got, []int{prev.PaidCalls + prev.PlanPaidCalls + 1}) || rep.PaidCalls != prev.PaidCalls+1 {
		t.Fatalf("события %v, было %d", got, prev.PaidCalls)
	}
}
