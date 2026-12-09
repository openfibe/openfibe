package run

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// worktreeCount возвращает число зарегистрированных рабочих копий репозитория (включая основную).
func worktreeCount(t *testing.T, repoDir string) int {
	t.Helper()
	cmd := exec.Command("git", "worktree", "list", "--porcelain")
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git worktree list: %v\n%s", err, string(out))
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "worktree ") {
			n++
		}
	}
	return n
}

// Прерывание, пока судья не ответил: прогон остаётся JUDGE_UNAVAILABLE с учтённым платным вызовом,
// а следующий fibe select доходит до судьи.
func TestSelectTaskInterruptedDuringJudgeStaysJudgeUnavailable(t *testing.T) {
	variants := []struct {
		name   string
		result func(ctx context.Context) (executor.ExecResult, error)
	}{
		{"ошибка отмены", func(ctx context.Context) (executor.ExecResult, error) {
			return executor.ExecResult{}, ctx.Err()
		}},
		{"отказ с флагом ошибки", func(ctx context.Context) (executor.ExecResult, error) {
			return executor.ExecResult{ExitCode: 143, IsError: true, ResultText: "Request interrupted"}, nil
		}},
	}
	for i, v := range variants {
		v := v
		taskID := "sel-int-" + string(rune('a'+i))
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			repoDir := initDemoRepo(t)
			prev := runJudgeUnavailable(t, repoDir, taskID)
			c1Before := readFile(t, filepath.Join(prev.RunDir, "c1.patch"))
			c2Before := readFile(t, filepath.Join(prev.RunDir, "c2.patch"))

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var judgeCalls, otherCalls int32
			ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				if !isJudgeCall(req) {
					atomic.AddInt32(&otherCalls, 1)
					return executor.ExecResult{ExitCode: 0}, nil
				}
				atomic.AddInt32(&judgeCalls, 1)
				cancel() // сигнал пришёл, пока работает судья
				<-ctx.Done()
				return v.result(ctx)
			}}

			rep, err := NewEngine(ex, uxProber()).SelectTask(ctx, selectSpec(repoDir, taskID))
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("прерванный fibe select должен вернуть ошибку, оборачивающую context.Canceled, получили %v", err)
			}
			if rep == nil {
				t.Fatalf("прерванный fibe select должен вернуть отчёт")
			}
			if rep.Status != StatusJudgeUnavailable {
				t.Fatalf("без ответа судьи статус должен остаться JUDGE_UNAVAILABLE, получили %s", rep.Status)
			}
			if rep.PaidCalls != prev.PaidCalls+1 {
				t.Fatalf("начатый вызов судьи должен быть учтён: было %d, стало %d", prev.PaidCalls, rep.PaidCalls)
			}
			if !strings.Contains(rep.JudgeUnavailable, "interrupted") {
				t.Fatalf("judge_unavailable должен упоминать прерывание, получили %q", rep.JudgeUnavailable)
			}
			if rep.Branch != "" || branchExists(t, repoDir, "fibe/"+taskID) {
				t.Fatalf("ветка не должна создаваться при прерывании")
			}
			if atomic.LoadInt32(&judgeCalls) != 1 || atomic.LoadInt32(&otherCalls) != 0 {
				t.Fatalf("ожидали ровно 1 вызов судьи и никаких других: judge=%d other=%d", judgeCalls, otherCalls)
			}
			if readFile(t, filepath.Join(rep.RunDir, "c1.patch")) != c1Before || readFile(t, filepath.Join(rep.RunDir, "c2.patch")) != c2Before {
				t.Fatalf("сохранённые патчи не должны меняться")
			}
			m := readReportMap(t, prev.RunDir)
			if m["status"] != "JUDGE_UNAVAILABLE" {
				t.Fatalf("report.json: status=%v", m["status"])
			}
			if v, _ := m["paid_calls"].(float64); int(v) != prev.PaidCalls+1 {
				t.Fatalf("report.json: paid_calls=%v, ожидали %d", m["paid_calls"], prev.PaidCalls+1)
			}
			if s, _ := m["judge_unavailable"].(string); !strings.Contains(s, "interrupted") {
				t.Fatalf("report.json: judge_unavailable=%v", m["judge_unavailable"])
			}
			if n := worktreeCount(t, repoDir); n != 1 {
				t.Fatalf("временная рабочая копия судьи должна быть убрана, зарегистрировано рабочих копий: %d", n)
			}

			// Повторный выбор в пределах того же потолка доходит до судьи и собирает ветку.
			again := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
			rep2, err := NewEngine(again, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, taskID))
			if err != nil {
				t.Fatalf("повторный SelectTask после прерывания: %v", err)
			}
			if again.judgeCalls != 1 {
				t.Fatalf("повторный fibe select должен дойти до судьи, вызовов: %d", again.judgeCalls)
			}
			if rep2.Status != StatusReadyForReview || rep2.Branch != "fibe/"+taskID {
				t.Fatalf("повторный выбор: status=%s branch=%s", rep2.Status, rep2.Branch)
			}
			if rep2.PaidCalls != prev.PaidCalls+2 {
				t.Fatalf("paid_calls после повторного выбора: ожидали %d, получили %d", prev.PaidCalls+2, rep2.PaidCalls)
			}
		})
	}
}

// Судья ответил, а прерывание пришло до завершения сборки ветки: действует правило D-011 —
// NEEDS_HUMAN, оплаченный ответ не ведёт к повторным платным fibe select.
func TestSelectTaskInterruptedAfterJudgeAnswerIsNeedsHuman(t *testing.T) {
	variants := []struct {
		name          string
		cancelInJudge bool // true — сигнал в момент ответа судьи; false — в начале сборки ветки
	}{
		{"сигнал в момент ответа судьи", true},
		{"сигнал в начале сборки ветки", false},
	}
	for i, v := range variants {
		v := v
		taskID := "sel-int-ans-" + string(rune('a'+i))
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			repoDir := initDemoRepo(t)
			prev := runJudgeUnavailable(t, repoDir, taskID)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var judgeCalls int32
			ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				if isJudgeCall(req) {
					atomic.AddInt32(&judgeCalls, 1)
					if v.cancelInJudge {
						cancel()
						<-ctx.Done()
					}
					return judgeAnswer("winner", "B"), nil
				}
				return executor.ExecResult{ExitCode: 0}, nil
			}}
			spec := selectSpec(repoDir, taskID)
			spec.OnEvent = func(ev Event) {
				if !v.cancelInJudge && ev.Kind == EventStageStart && ev.Stage == StageBranch {
					cancel()
				}
			}

			rep, err := NewEngine(ex, uxProber()).SelectTask(ctx, spec)
			if err == nil {
				t.Fatalf("прерванная сборка ветки должна вернуть ошибку")
			}
			if rep == nil || rep.Status != StatusNeedsHuman {
				t.Fatalf("после ответа судьи любой сбой — NEEDS_HUMAN, получили %+v", rep)
			}
			if rep.JudgeUnavailable != "" {
				t.Fatalf("judge_unavailable должен быть пуст после ответа судьи, получили %q", rep.JudgeUnavailable)
			}
			if rep.PaidCalls != prev.PaidCalls+1 {
				t.Fatalf("paid_calls: было %d, стало %d", prev.PaidCalls, rep.PaidCalls)
			}
			if rep.Branch != "" || branchExists(t, repoDir, "fibe/"+taskID) {
				t.Fatalf("ветка не должна создаваться при прерывании сборки")
			}
			if m := readReportMap(t, prev.RunDir); m["status"] != "NEEDS_HUMAN" {
				t.Fatalf("report.json: status=%v", m["status"])
			}

			// Повторный fibe select отказывает без вызова судьи.
			again := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
			if _, err := NewEngine(again, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, taskID)); err == nil {
				t.Fatalf("повторный fibe select после оплаченного ответа должен отказывать")
			}
			if again.judgeCalls != 0 {
				t.Fatalf("повторный fibe select не должен вызывать судью, вызовов: %d", again.judgeCalls)
			}
		})
	}
}

// INTERRUPTED — конечный статус: fibe select его не допрогоняет.
func TestSelectTaskRefusesInterruptedRun(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			cancel()
			return waitCanceled(ctx)
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, uxSpec(repoDir, "sel-int-refuse"))
	if rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("подготовительный RunTask: ожидали INTERRUPTED, получили rep=%+v err=%v", rep, err)
	}

	again := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
	_, err = NewEngine(again, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-int-refuse"))
	if err == nil || !strings.Contains(err.Error(), "INTERRUPTED") {
		t.Fatalf("fibe select для INTERRUPTED должен отказать с упоминанием статуса, получили %v", err)
	}
	if again.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться для прогона INTERRUPTED, вызовов: %d", again.judgeCalls)
	}
	if branchExists(t, repoDir, "fibe/sel-int-refuse") {
		t.Fatalf("ветка не должна создаваться")
	}
}
