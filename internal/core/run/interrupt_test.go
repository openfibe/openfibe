package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// --- общие хелперы для тестов fix-signal-handling ---

// waitCanceled имитирует агента, которого завершили по отмене контекста.
func waitCanceled(ctx context.Context) (executor.ExecResult, error) {
	select {
	case <-ctx.Done():
		return executor.ExecResult{}, ctx.Err()
	case <-time.After(30 * time.Second):
		return executor.ExecResult{}, errors.New("тест: контекст так и не был отменён")
	}
}

func isPaidImplCall(req executor.ExecRequest) bool {
	return req.Mode == executor.ModeImplement && req.Profile.Lane == config.LanePaid
}

func isAdvisoryCall(req executor.ExecRequest) bool {
	return req.Mode == executor.ModeReadOnly && req.Profile.Lane == config.LaneFree
}

// assertInterrupted проверяет общий контракт прерванного после предполётной проверки прогона.
func assertInterrupted(t *testing.T, repoDir, taskID string, rep *RunReport, err error) map[string]any {
	t.Helper()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("прерванный прогон должен вернуть ошибку, оборачивающую context.Canceled, получили %v", err)
	}
	if rep == nil {
		t.Fatalf("после предполётной проверки прерванный прогон должен вернуть отчёт")
	}
	if rep.Status != StatusInterrupted || string(rep.Status) != "INTERRUPTED" {
		t.Fatalf("ожидали статус INTERRUPTED, получили %q", rep.Status)
	}
	if !strings.Contains(rep.Error, "interrupted") {
		t.Fatalf("поле Error должно называть прерывание, получили %q", rep.Error)
	}
	if rep.JudgeUnavailable != "" || rep.ProbesUnavailable != "" {
		t.Fatalf("прерывание — не отказ агента: judge_unavailable=%q probes_unavailable=%q", rep.JudgeUnavailable, rep.ProbesUnavailable)
	}
	if rep.Branch != "" || branchExists(t, repoDir, "fibe/"+taskID) {
		t.Fatalf("ветка fibe/%s не должна создаваться при прерывании", taskID)
	}
	if _, statErr := os.Stat(filepath.Join(rep.RunDir, "c0.patch")); statErr == nil {
		t.Fatalf("для незавершённых кандидатов не должны создаваться файлы (найден c0.patch)")
	}
	m := readReportMap(t, rep.RunDir)
	if m["status"] != "INTERRUPTED" {
		t.Fatalf("report.json: status=%v", m["status"])
	}
	if s, _ := m["error"].(string); !strings.Contains(s, "interrupted") {
		t.Fatalf("report.json: error=%v", m["error"])
	}
	if s, _ := m["judge_unavailable"].(string); s != "" {
		t.Fatalf("report.json: judge_unavailable должен быть пуст, получили %q", s)
	}
	if s, _ := m["probes_unavailable"].(string); s != "" {
		t.Fatalf("report.json: probes_unavailable должен быть пуст, получили %q", s)
	}
	return m
}

// assertLastEventInterrupted проверяет, что прогресс завершился событием task_done со статусом INTERRUPTED.
func assertLastEventInterrupted(t *testing.T, events []Event) {
	t.Helper()
	if len(events) == 0 {
		t.Fatalf("нет ни одного события прогресса")
	}
	last := events[len(events)-1]
	if last.Kind != EventTaskDone || last.Status != StatusInterrupted {
		t.Fatalf("последним должно быть task_done со статусом INTERRUPTED, получили kind=%s status=%s", last.Kind, last.Status)
	}
	if !strings.Contains(last.Reason, "interrupted") {
		t.Fatalf("task_done должен нести причину прерывания, получили %q", last.Reason)
	}
}

// --- прерывание на шаге судьи ---

func TestRunTaskInterruptedDuringJudge(t *testing.T) {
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
		{"обрывок ответа", func(ctx context.Context) (executor.ExecResult, error) {
			return executor.ExecResult{ExitCode: 143, ResultText: `{"verdict":"win`}, nil
		}},
		{"полный ответ в момент прерывания", func(ctx context.Context) (executor.ExecResult, error) {
			return judgeAnswer("winner", "B"), nil
		}},
	}
	for i, v := range variants {
		v := v
		taskID := "int-judge-" + string(rune('a'+i))
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			repoDir := initDemoRepo(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var localCalls, judgeCalls, otherPaid int32
			exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				switch {
				case isJudgeCall(req):
					atomic.AddInt32(&judgeCalls, 1)
					cancel() // сигнал пришёл, пока работает судья
					<-ctx.Done()
					return v.result(ctx)
				case isLocalCall(req):
					atomic.AddInt32(&localCalls, 1)
					writeFix(req)
					return executor.ExecResult{ExitCode: 0}, nil
				default:
					atomic.AddInt32(&otherPaid, 1)
					return executor.ExecResult{ExitCode: 0}, nil
				}
			}}

			rec := &eventRecorder{}
			spec := uxSpec(repoDir, taskID)
			spec.OnEvent = rec.handle
			rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

			assertInterrupted(t, repoDir, taskID, rep, err)
			assertLastEventInterrupted(t, rec.events)
			if rep.PaidCalls != 1 {
				t.Fatalf("начатый вызов судьи должен быть учтён: ожидали PaidCalls=1, получили %d", rep.PaidCalls)
			}
			if got := atomic.LoadInt32(&judgeCalls); got != 1 {
				t.Fatalf("ожидали ровно 1 вызов судьи, получили %d", got)
			}
			if got := atomic.LoadInt32(&localCalls); got != 2 {
				t.Fatalf("repair(1) не должен запускаться после прерывания: локальных вызовов %d, ожидали 2", got)
			}
			if rep.Repair != nil || rep.Escalated || atomic.LoadInt32(&otherPaid) != 0 {
				t.Fatalf("после прерывания не должно быть repair(1) и эскалации: repair=%v escalated=%v", rep.Repair != nil, rep.Escalated)
			}
			for _, f := range []string{"c1.patch", "c2.patch"} {
				if strings.TrimSpace(readFile(t, filepath.Join(rep.RunDir, f))) == "" {
					t.Fatalf("патч %s должен быть сохранён", f)
				}
			}
			if rep.WinnerIndex != 0 {
				t.Fatalf("ответ судьи в момент прерывания не должен давать победителя, получили winner=%d", rep.WinnerIndex)
			}
		})
	}
}

// --- прерывание на шаге зондов ---

func TestRunTaskInterruptedDuringProbes(t *testing.T) {
	variants := []struct {
		name   string
		result func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
	}{
		{"таймаут в ответе исполнителя", func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
			return executor.ExecResult{TimedOut: true}, nil
		}},
		{"недописанный зонд и обычный выход", func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
			_ = os.WriteFile(filepath.Join(req.WorkDir, "fibe_probe_01_test.go"),
				[]byte("package demo\n\nimport \"testing\"\n\nfunc TestProbeHalf(t *testing.T) {\n"), 0o644)
			return executor.ExecResult{ExitCode: 143}, nil
		}},
	}
	for i, v := range variants {
		v := v
		taskID := "int-probe-" + string(rune('a'+i))
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			repoDir := initDemoRepo(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var probeCalls, judgeCalls int32
			exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				switch {
				case isProbeCall(req):
					atomic.AddInt32(&probeCalls, 1)
					cancel()
					<-ctx.Done()
					return v.result(ctx, req)
				case isJudgeCall(req):
					atomic.AddInt32(&judgeCalls, 1)
					return judgeAnswer("winner", "B"), nil
				}
				writeFix(req)
				return executor.ExecResult{ExitCode: 0}, nil
			}}

			spec := uxSpec(repoDir, taskID)
			spec.ForceProbes = true
			rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

			assertInterrupted(t, repoDir, taskID, rep, err)
			if atomic.LoadInt32(&probeCalls) != 1 {
				t.Fatalf("ожидали 1 вызов probe_author, получили %d", probeCalls)
			}
			if atomic.LoadInt32(&judgeCalls) != 0 {
				t.Fatalf("судья не должен вызываться после прерывания на зондах")
			}
			if rep.PaidCalls != 1 {
				t.Fatalf("ожидали PaidCalls=1 (начатый вызов зондов), получили %d", rep.PaidCalls)
			}
			if rep.Probes != nil {
				t.Fatalf("недописанные зонды не должны собираться в матрицу")
			}
		})
	}
}

// --- прерывание во время роя ---

func TestRunTaskInterruptedDuringSwarmKeepsOnlyFinishedCandidate(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	slowStarted := make(chan struct{})
	var slowOnce sync.Once
	var paidCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if !isLocalCall(req) {
			atomic.AddInt32(&paidCalls, 1)
			return executor.ExecResult{ExitCode: 0}, nil
		}
		if strings.Contains(req.SystemAppend, "surgical") {
			writeFix(req) // c1 завершается сразу и проходит гейт
			return executor.ExecResult{ExitCode: 0}, nil
		}
		slowOnce.Do(func() { close(slowStarted) })
		return waitCanceled(ctx) // c2 работает до прерывания
	}}

	var mu sync.Mutex
	var events []Event
	spec := uxSpec(repoDir, "int-swarm")
	spec.OnEvent = func(ev Event) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
		// Сигнал приходит, когда c1 уже получил итог гейта, а c2 ещё работает.
		if ev.Kind == EventCandidateDone && ev.Index == 1 {
			select {
			case <-slowStarted:
			case <-time.After(20 * time.Second):
			}
			cancel()
		}
	}
	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

	m := assertInterrupted(t, repoDir, "int-swarm", rep, err)
	assertLastEventInterrupted(t, events)
	if rep.PaidCalls != 0 || atomic.LoadInt32(&paidCalls) != 0 {
		t.Fatalf("платные шаги не должны запускаться: PaidCalls=%d вызовов=%d", rep.PaidCalls, paidCalls)
	}
	if len(rep.Candidates) != 1 || rep.Candidates[0].Index != 1 || !rep.Candidates[0].GatePassed {
		t.Fatalf("в отчёте должен остаться только завершённый зелёный c1, получили %+v", rep.Candidates)
	}
	if cands, _ := m["candidates"].([]any); len(cands) != 1 {
		t.Fatalf("report.json: ожидали 1 кандидата, получили %v", m["candidates"])
	}
	for _, f := range []string{"c1.patch", "c1.gate.log"} {
		if _, statErr := os.Stat(filepath.Join(rep.RunDir, f)); statErr != nil {
			t.Fatalf("артефакт завершённого кандидата %s не сохранён: %v", f, statErr)
		}
	}
	for _, f := range []string{"c2.patch", "c2.gate.log"} {
		if _, statErr := os.Stat(filepath.Join(rep.RunDir, f)); statErr == nil {
			t.Fatalf("для незавершённого кандидата не должен создаваться файл %s", f)
		}
	}
	for _, ev := range events {
		if ev.Kind == EventCandidateDone && ev.Index != 1 {
			t.Fatalf("событие итога для незавершённого кандидата не должно порождаться: %+v", ev)
		}
		if ev.Kind == EventStageStart && ev.Stage != StagePreflight && ev.Stage != StageSwarm {
			t.Fatalf("после прерывания роя новые шаги не начинаются, получили шаг %q", ev.Stage)
		}
	}
}

func TestRunTaskInterruptedSwarmInQualityCountsPaidCandidate(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var paidImplCalls, checkerCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isPaidImplCall(req):
			atomic.AddInt32(&paidImplCalls, 1)
			cancel() // сигнал пришёл, пока работает платный кандидат роя
			return waitCanceled(ctx)
		case isLocalCall(req):
			return waitCanceled(ctx)
		}
		atomic.AddInt32(&checkerCalls, 1)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	spec := uxSpec(repoDir, "int-quality")
	spec.Slider = SliderQuality
	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

	assertInterrupted(t, repoDir, "int-quality", rep, err)
	if atomic.LoadInt32(&paidImplCalls) != 1 {
		t.Fatalf("ожидали 1 запуск платного кандидата, получили %d", paidImplCalls)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("начатый платный кандидат должен быть учтён: ожидали PaidCalls=1, получили %d", rep.PaidCalls)
	}
	if len(rep.Candidates) != 0 {
		t.Fatalf("ни один кандидат не завершился — в отчёте их быть не должно, получили %+v", rep.Candidates)
	}
	if atomic.LoadInt32(&checkerCalls) != 0 {
		t.Fatalf("зонды и судья не должны запускаться после прерывания роя")
	}
}

// --- прерывание на судье repair-кандидата ---

func TestRunTaskInterruptedDuringRepairJudge(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var judgeCalls, paidImplCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isJudgeCall(req):
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			cancel() // сигнал пришёл, пока работает судья repair-кандидата
			return waitCanceled(ctx)
		case isPaidImplCall(req):
			atomic.AddInt32(&paidImplCalls, 1)
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, uxSpec(repoDir, "int-repjudge"))

	assertInterrupted(t, repoDir, "int-repjudge", rep, err)
	if rep.PaidCalls != 2 {
		t.Fatalf("ожидали PaidCalls=2 (судья + начатый судья repair), получили %d", rep.PaidCalls)
	}
	if strings.TrimSpace(readFile(t, filepath.Join(rep.RunDir, "repair1.patch"))) == "" {
		t.Fatalf("repair1.patch должен быть сохранён")
	}
	if rep.Escalated || atomic.LoadInt32(&paidImplCalls) != 0 {
		t.Fatalf("эскалация не должна запускаться после прерывания")
	}
}

// --- прерывание во время эскалации и критика-консультанта ---

func TestRunTaskInterruptedDuringEscalation(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var escCalls, advisoryCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isAdvisoryCall(req):
			atomic.AddInt32(&advisoryCalls, 1)
			return executor.ExecResult{ExitCode: 0, ResultText: "совет"}, nil
		case isPaidImplCall(req):
			atomic.AddInt32(&escCalls, 1)
			cancel() // сигнал пришёл, пока работает escalate(1)
			return waitCanceled(ctx)
		}
		// Локальные попытки (best_of_n и repair1) оставляют баг — гейт красный.
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, uxSpec(repoDir, "int-esc"))

	assertInterrupted(t, repoDir, "int-esc", rep, err)
	if atomic.LoadInt32(&escCalls) != 1 {
		t.Fatalf("ожидали 1 запуск эскалации, получили %d", escCalls)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("начатая эскалация должна быть учтена: ожидали PaidCalls=1, получили %d", rep.PaidCalls)
	}
	if atomic.LoadInt32(&advisoryCalls) != 0 {
		t.Fatalf("критик-консультант не должен запускаться после прерывания эскалации")
	}
}

func TestRunTaskInterruptedDuringAdvisoryCritic(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var advisoryCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isAdvisoryCall(req):
			atomic.AddInt32(&advisoryCalls, 1)
			cancel() // сигнал пришёл, пока работает критик-консультант
			return waitCanceled(ctx)
		case isPaidImplCall(req):
			// Эскалация чинит Add и проходит гейт.
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
			return executor.ExecResult{ExitCode: 0}, nil
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, uxSpec(repoDir, "int-critic"))

	assertInterrupted(t, repoDir, "int-critic", rep, err)
	if atomic.LoadInt32(&advisoryCalls) != 1 {
		t.Fatalf("ожидали 1 вызов критика-консультанта, получили %d", advisoryCalls)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("оплаченная эскалация должна остаться учтённой: ожидали PaidCalls=1, получили %d", rep.PaidCalls)
	}
}

// --- прерывание после ответа судьи, до завершения сборки ветки ---

func TestRunTaskInterruptedAfterJudgeBeforeBranch(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("winner", "B"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	spec := uxSpec(repoDir, "int-branch")
	spec.OnEvent = func(ev Event) {
		if ev.Kind == EventStageStart && ev.Stage == StageBranch {
			cancel() // сигнал пришёл в начале сборки ветки
		}
	}
	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

	assertInterrupted(t, repoDir, "int-branch", rep, err)
	if rep.PaidCalls != 1 {
		t.Fatalf("ожидали PaidCalls=1 (судья ответил), получили %d", rep.PaidCalls)
	}
	if j := readFile(t, filepath.Join(rep.RunDir, "judge.json")); !strings.Contains(j, "winner") {
		t.Fatalf("judge.json должен содержать оплаченный вердикт, получили %q", j)
	}
}

// --- прерывание до конца предполётной проверки ---

func TestRunTaskInterruptedBeforePreflightReturnsNoReport(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var calls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		atomic.AddInt32(&calls, 1)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, uxSpec(repoDir, "int-pre"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали ошибку, оборачивающую context.Canceled, получили %v", err)
	}
	if rep != nil {
		t.Fatalf("до конца предполётной проверки отчёта быть не должно, получили статус %s", rep.Status)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("ни кандидаты, ни платные агенты не должны запускаться, вызовов исполнителя: %d", calls)
	}
	if _, statErr := os.Stat(filepath.Join(repoDir, ".fibe", "runs", "int-pre", "report.json")); statErr == nil {
		t.Fatalf("report.json не должен создаваться до конца предполётной проверки")
	}
}
