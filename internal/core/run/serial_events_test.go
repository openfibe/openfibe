package run

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// serial-commands 1.4, спека cli-run «Ожидание и проверка кандидата в событиях».

func seRun(t *testing.T, id string, serial bool, native bool) []Event {
	t.Helper()
	rec := &eventRecorder{}
	spec := uxSpec(initDemoRepo(t), id)
	spec.Config.Toolchain = &config.ToolchainConfig{Name: "go", Serial: serial}
	for name, p := range spec.Config.Profiles {
		if p.Lane != config.LanePaid {
			p.Executor = config.ExecutorCLI
			if native {
				p.Executor = config.ExecutorNative
			}
			spec.Config.Profiles[name] = p
		}
	}
	spec.OnEvent = rec.handle
	ex := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("winner", "A"), nil
		}
		writeFix(req)
		return executor.ExecResult{}, nil
	}}
	if _, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	return rec.events
}

// seGates — число начал гейта по кандидатам и число ожиданий.
func seGates(t *testing.T, events []Event) (started map[int]int, waiting int) {
	t.Helper()
	started = map[int]int{}
	for _, ev := range events {
		switch {
		case ev.Kind != EventCandidateGate:
		case ev.Lens == "":
			t.Errorf("событие гейта без ракурса: %+v", ev)
		case ev.Waiting:
			waiting++
		default:
			started[ev.Index]++
		}
	}
	return started, waiting
}

// Сценарий «Очереди нет».
func TestGateEventsWithoutSerial(t *testing.T) {
	events := seRun(t, "se-off", false, true)
	started, waiting := seGates(t, events)
	if len(started) < 2 || started[1] != 1 || started[2] != 1 || waiting != 0 {
		t.Errorf("начала %v, ожиданий %d", started, waiting)
	}
}

// Сценарий «Гейт ждёт»: начало гейта — только после итога предыдущего.
func TestGateEventsSerial(t *testing.T) {
	events := seRun(t, "se-on", true, true)
	started, _ := seGates(t, events)
	if len(started) < 2 {
		t.Fatalf("начала %v", started)
	}
	seOneByOne(t, events, EventCandidateGate)
}

// Сценарий «Кандидат `cli` ждёт очереди».
func TestStartEventsSerialCLI(t *testing.T) {
	seOneByOne(t, seRun(t, "se-cli", true, false), EventCandidateStart)
}

// seOneByOne — между началом вида kind и итогом того же кандидата нет начала другого.
func seOneByOne(t *testing.T, events []Event, kind EventKind) {
	t.Helper()
	open, n := 0, 0
	for _, ev := range events {
		switch {
		case ev.Kind == EventCandidateDone && ev.Index == open:
			open = 0
		case ev.Kind == kind && !ev.Waiting:
			if open != 0 {
				t.Errorf("%s %d при незаконченном %d", kind, ev.Index, open)
			}
			open = ev.Index
			n++
		}
	}
	if n < 2 || open != 0 {
		t.Errorf("%s: начал %d, незаконченный %d", kind, n, open)
	}
}
