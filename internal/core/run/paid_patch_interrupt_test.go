package run

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
)

// Тесты требования «Оплаченный патч при прерывании» (change keep-paid-patch-on-interrupt).

// ppFlag — файл, который заглушка исполнителя кладёт в рабочую копию: гейт такой копии
// отмечает свой старт и ждёт отмены.
const ppFlag = "pp.flag"

// ppGate — команда гейта: в копии с ppFlag создаёт файл started и ждёт, иначе гоняет тесты.
func ppGate(started string) string {
	return fmt.Sprintf("if [ -f %s ]; then touch %q; sleep 20; fi; go test -count=1 ./...", ppFlag, started)
}

// ppCancelOnFile отменяет контекст, когда появляется файл path (гейт стартовал).
func ppCancelOnFile(path string, cancel context.CancelFunc) {
	go func() {
		deadline := time.Now().Add(90 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(path); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
}

func ppSetFlag(req executor.ExecRequest) {
	_ = os.WriteFile(filepath.Join(req.WorkDir, ppFlag), []byte("x\n"), 0o644)
}

// ppEvents собирает события прогресса.
type ppEvents struct {
	mu   sync.Mutex
	list []Event
}

func (p *ppEvents) add(ev Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.list = append(p.list, ev)
}

func (p *ppEvents) candDone(index int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, ev := range p.list {
		if ev.Kind == EventCandidateDone && ev.Index == index {
			return true
		}
	}
	return false
}

func ppNoFile(t *testing.T, runDir string, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(runDir, n)); err == nil {
			t.Fatalf("файл %s не должен создаваться", n)
		}
	}
}

// Сценарий «Прерывание во время гейта эскалации».
func TestPaidPatchKeptWhenEscalationGateInterrupted(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	started := filepath.Join(t.TempDir(), "esc-gate-started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ppCancelOnFile(started, cancel)

	var advisoryCalls int32
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isAdvisoryCall(req):
			atomic.AddInt32(&advisoryCalls, 1)
			return executor.ExecResult{ExitCode: 0, ResultText: "совет"}, nil
		case isPaidImplCall(req):
			writeFix(req) // escalate(1) чинит баг; его гейт ждёт отмены
			ppSetFlag(req)
		}
		// Локальные попытки (best_of_n и repair1) оставляют баг — гейт красный.
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	events := &ppEvents{}
	spec := uxSpec(repoDir, "pp-esc-gate")
	spec.GateCmd = ppGate(started)
	spec.OnEvent = events.add
	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

	m := assertInterrupted(t, repoDir, "pp-esc-gate", rep, err)
	if rep.PaidCalls != 1 {
		t.Fatalf("ожидали PaidCalls=1, получили %d", rep.PaidCalls)
	}
	if rep.Escalation == nil || !rep.Escalation.GateInterrupted || rep.Escalation.GatePassed {
		t.Fatalf("эскалация с прерванным гейтом должна быть в отчёте с GateInterrupted: %+v", rep.Escalation)
	}
	esc, _ := m["escalation"].(map[string]any)
	if esc == nil || esc["gate_interrupted"] != true || esc["gate_passed"] != false {
		t.Fatalf("report.json: escalation=%v", m["escalation"])
	}
	if patch := readFile(t, filepath.Join(rep.RunDir, "escalate.patch")); !strings.Contains(patch, "return a + b") {
		t.Fatalf("escalate.patch должен содержать оплаченное изменение calc.go:\n%s", patch)
	}
	if log, rErr := os.ReadFile(filepath.Join(rep.RunDir, "escalate.gate.log")); rErr != nil || len(log) != 0 {
		t.Fatalf("escalate.gate.log должен существовать и быть пуст: %q, %v", log, rErr)
	}
	if atomic.LoadInt32(&advisoryCalls) != 0 {
		t.Fatalf("критик-консультант не должен вызываться")
	}
	if events.candDone(rep.Escalation.Index) {
		t.Fatalf("событие итога для эскалации с прерванным гейтом не порождается")
	}
}

// Сценарий «Прерывание во время гейта платного кандидата роя».
func TestPaidPatchKeptWhenQualityCandidateGateInterrupted(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	started := filepath.Join(t.TempDir(), "paid-gate-started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ppCancelOnFile(started, cancel)

	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isPaidImplCall(req):
			writeFix(req) // платный кандидат c3 ответил; его гейт ждёт отмены
			ppSetFlag(req)
			return executor.ExecResult{ExitCode: 0}, nil
		case isLocalCall(req):
			return waitCanceled(ctx) // локальные кандидаты ещё работают
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	events := &ppEvents{}
	spec := uxSpec(repoDir, "pp-quality")
	spec.Slider = SliderQuality
	spec.GateCmd = ppGate(started)
	spec.OnEvent = events.add
	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

	m := assertInterrupted(t, repoDir, "pp-quality", rep, err)
	if len(rep.Candidates) != 1 || rep.Candidates[0].Index != 3 || !rep.Candidates[0].GateInterrupted || rep.Candidates[0].GatePassed {
		t.Fatalf("в отчёте должен остаться только платный c3 с GateInterrupted, получили %+v", rep.Candidates)
	}
	cands, _ := m["candidates"].([]any)
	if len(cands) != 1 {
		t.Fatalf("report.json: ожидали 1 кандидата, получили %v", m["candidates"])
	}
	c3, _ := cands[0].(map[string]any)
	if c3["index"] != float64(3) || c3["gate_interrupted"] != true || c3["gate_passed"] != false {
		t.Fatalf("report.json: кандидат %v", c3)
	}
	patch := readFile(t, filepath.Join(rep.RunDir, "c3.patch"))
	if !strings.Contains(patch, "return a + b") {
		t.Fatalf("c3.patch должен содержать оплаченное изменение calc.go:\n%s", patch)
	}
	if got := rep.ArtifactSHA256["c3.patch"]; got == "" || got != sha256Hex([]byte(patch)) {
		t.Fatalf("сумма c3.patch в отчёте %q не равна сумме файла %q", got, sha256Hex([]byte(patch)))
	}
	ppNoFile(t, rep.RunDir, "c1.patch", "c2.patch")
	if events.candDone(3) {
		t.Fatalf("событие итога для c3 с прерванным гейтом не порождается")
	}
}

// Сценарий «Сигнал до начала гейта»: исполнитель вернул результат, контекст отменён до диффа.
func TestPaidPatchKeptWhenSignalArrivesWithAnswer(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	started := filepath.Join(t.TempDir(), "esc-gate-started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isPaidImplCall(req) {
			writeFix(req)
			ppSetFlag(req)
			cancel() // сигнал пришёл в момент ответа escalate(1): дифф ещё не снят
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	spec := uxSpec(repoDir, "pp-answer")
	spec.GateCmd = ppGate(started)
	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

	assertInterrupted(t, repoDir, "pp-answer", rep, err)
	if rep.Escalation == nil || !rep.Escalation.GateInterrupted || rep.Escalation.GatePassed {
		t.Fatalf("эскалация должна быть в отчёте с GateInterrupted: %+v", rep.Escalation)
	}
	if patch := readFile(t, filepath.Join(rep.RunDir, "escalate.patch")); !strings.Contains(patch, "return a + b") {
		t.Fatalf("escalate.patch должен содержать оплаченное изменение calc.go:\n%s", patch)
	}
	if _, statErr := os.Stat(started); statErr == nil {
		t.Fatalf("команда гейта эскалации после сигнала запускаться не должна")
	}
}

// Сценарий «Эскалация с готовым итогом в момент сигнала»: дисквалификация — итог без гейта.
func TestEscalationFinishedAtSignalIsRecorded(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isPaidImplCall(req) {
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc_test.go"), []byte("package demo\n\n// тест ослаблен\n"), 0o644)
			cancel()
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	events := &ppEvents{}
	spec := uxSpec(repoDir, "pp-done")
	spec.OnEvent = events.add
	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

	m := assertInterrupted(t, repoDir, "pp-done", rep, err)
	if rep.Escalation == nil || rep.Escalation.DQ != gate.DQTestTampered || rep.Escalation.GateInterrupted {
		t.Fatalf("завершившаяся эскалация должна быть в отчёте с DQ_TEST_TAMPERED без GateInterrupted: %+v", rep.Escalation)
	}
	esc, _ := m["escalation"].(map[string]any)
	if esc == nil || esc["dq"] != string(gate.DQTestTampered) {
		t.Fatalf("report.json: escalation=%v", m["escalation"])
	}
	if _, has := esc["gate_interrupted"]; has {
		t.Fatalf("report.json: gate_interrupted у завершившейся эскалации быть не должно: %v", esc)
	}
	if patch := readFile(t, filepath.Join(rep.RunDir, "escalate.patch")); !strings.Contains(patch, "calc_test.go") {
		t.Fatalf("escalate.patch должен содержать изменение calc_test.go:\n%s", patch)
	}
	if events.candDone(rep.Escalation.Index) {
		t.Fatalf("событие итога для эскалации прерванного прогона не порождается")
	}
}

// Изменённый сценарий «Прерывание во время эскалации»: исполнитель ещё работает — записи и патча нет.
func TestNoEscalationRecordWhenPaidExecutorInterrupted(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isPaidImplCall(req) {
			writeFix(req) // частичные правки без ответа исполнителя патчем не считаются
			cancel()
			return waitCanceled(ctx)
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, uxSpec(repoDir, "pp-noanswer"))

	m := assertInterrupted(t, repoDir, "pp-noanswer", rep, err)
	if rep.PaidCalls != 1 {
		t.Fatalf("начатая эскалация должна быть учтена: PaidCalls=%d", rep.PaidCalls)
	}
	if rep.Escalation != nil {
		t.Fatalf("записи эскалации быть не должно: %+v", rep.Escalation)
	}
	if _, has := m["escalation"]; has {
		t.Fatalf("report.json: escalation быть не должно: %v", m["escalation"])
	}
	ppNoFile(t, rep.RunDir, "escalate.patch")
}

// Сценарий «Локальные кандидаты прерваны во время гейта»: бесплатный патч в отчёт не попадает.
func TestLocalCandidateGateInterruptedNotKept(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	started := filepath.Join(t.TempDir(), "local-gate-started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ppCancelOnFile(started, cancel)

	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isLocalCall(req) {
			writeFix(req)
			ppSetFlag(req)
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	spec := uxSpec(repoDir, "pp-local")
	spec.GateCmd = ppGate(started)
	rep, err := NewEngine(exec, uxProber()).RunTask(ctx, spec)

	m := assertInterrupted(t, repoDir, "pp-local", rep, err)
	if len(rep.Candidates) != 0 {
		t.Fatalf("локальные кандидаты с прерванным гейтом в отчёт не попадают: %+v", rep.Candidates)
	}
	if cands, _ := m["candidates"].([]any); len(cands) != 0 {
		t.Fatalf("report.json: candidates=%v", m["candidates"])
	}
	ppNoFile(t, rep.RunDir, "c1.patch", "c2.patch")
}
