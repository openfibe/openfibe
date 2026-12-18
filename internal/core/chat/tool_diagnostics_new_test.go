// Диагностика отмен инструментов (diagnose-tool-context-cancellation) в ходах:
// приёмник типизированных событий подключается через конструктор сервиса и
// включается только при OPENFIBE_TOOL_DIAGNOSTICS=1. Ход, закрытие сервера и
// исход каждого вызова видны отдельно; результаты инструментов и правила
// снимков диагностика не меняет.
package chat_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/tooldiag"
)

// tdSink — приёмник типизированных событий в памяти.
type tdSink struct {
	mu     sync.Mutex
	events []tooldiag.Event
}

func (s *tdSink) Emit(ev tooldiag.Event) {
	s.mu.Lock()
	s.events = append(s.events, ev)
	s.mu.Unlock()
}

func (s *tdSink) all() []tooldiag.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]tooldiag.Event(nil), s.events...)
}

// tdWaitEvent ждёт событие по условию; иначе падает через предел.
func tdWaitEvent(t *testing.T, s *tdSink, what string, pred func(tooldiag.Event) bool) tooldiag.Event {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		for _, ev := range s.all() {
			if pred(ev) {
				return ev
			}
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("не дождались: %s; события: %+v", what, s.all())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// tdWaitCalls ждёт n разных начал вызовов по условию.
func tdWaitCalls(t *testing.T, s *tdSink, n int, pred func(tooldiag.Event) bool) []tooldiag.Event {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var out []tooldiag.Event
	for {
		out = nil
		for _, ev := range s.all() {
			if pred(ev) {
				out = append(out, ev)
			}
		}
		if len(out) >= n {
			return out[:n]
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("не дождались %d начал вызова: %+v", n, s.all())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func tdOptions(sink *tdSink) func(*chat.Options) {
	return func(o *chat.Options) { o.ToolDiag = sink }
}

// Сценарий «Хронология вызова»: ход с вызовом инструмента при включённой
// диагностике — начало и конец вызова с ID хода и вызова, закрытие сервера;
// результат инструмента и содержимое запроса в события не попадают.
func TestToolDiagnosticsCodexWiring(t *testing.T) {
	t.Setenv(tooldiag.EnvGate, "1")
	sink := &tdSink{}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Text: "Reading.", Calls: []codextest.AppCall{cxCall("exec-1", "read_file", `{"path":"a.txt"}`)}},
			codextest.Reply{Text: "Done."}),
	}}, fakeScript{}, tdOptions(sink))
	c.write("a.txt", "alpha")
	if got := rvtTurn(c.chtEnv, c.id, 1, "hi", 0); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	start := tdWaitEvent(t, sink, "начало вызова", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindCallStart && ev.Tool == "read_file"
	})
	if start.Call == "" || start.Turn == "" {
		t.Errorf("начало вызова без ID: %+v", start)
	}
	end := tdWaitEvent(t, sink, "конец вызова", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindCallEnd && ev.Call == start.Call
	})
	if end.Outcome != tooldiag.OutcomeOK {
		t.Errorf("конец вызова: %+v", end)
	}
	tdWaitEvent(t, sink, "закрытие сервера", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindServerClose || ev.Cause == tooldiag.CauseServerClose
	})
	// Результаты инструментов диагностика не меняет.
	if a := codextest.Answers(c.log)["exec-1"]; a.IsError || !strings.Contains(a.Text, "alpha") {
		t.Errorf("ответ инструмента: %+v", a)
	}
	// Содержимое запроса и пути в безопасных полях не несутся.
	raw, err := json.Marshal(sink.all())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"a.txt", c.root} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("события несут %q: %s", bad, raw)
		}
	}
}

// Выключенный режим: без OPENFIBE_TOOL_DIAGNOSTICS=1 приёмщик молчит,
// ход и результаты идут как прежде.
func TestToolDiagnosticsOffByDefault(t *testing.T) {
	t.Setenv(tooldiag.EnvGate, "")
	sink := &tdSink{}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Text: "Reading.", Calls: []codextest.AppCall{cxCall("exec-1", "read_file", `{"path":"a.txt"}`)}},
			codextest.Reply{Text: "Done."}),
	}}, fakeScript{}, tdOptions(sink))
	c.write("a.txt", "alpha")
	if got := rvtTurn(c.chtEnv, c.id, 1, "hi", 0); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if a := codextest.Answers(c.log)["exec-1"]; a.IsError || !strings.Contains(a.Text, "alpha") {
		t.Errorf("ответ инструмента: %+v", a)
	}
	if evs := sink.all(); len(evs) != 0 {
		t.Errorf("выключенная диагностика пишет события: %+v", evs)
	}
}

// Сценарий «Остановка хода»: пользователь остановил ход с двумя активными
// запросами — видны причина остановки хода, закрытие сервера и исход каждого
// запроса; действия не запускаются до отмены.
func TestToolDiagnosticsStopTurnTwoCalls(t *testing.T) {
	t.Setenv(tooldiag.EnvGate, "1")
	sink := &tdSink{}
	calls := []codextest.AppCall{
		cxCall("exec-1", "terminal", `{"command":"sleep 2"}`),
		cxCall("exec-2", "terminal", `{"command":"sleep 2"}`),
	}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Calls: calls, Parallel: true}),
	}}, fakeScript{}, tdOptions(sink))
	c.must(c.svc.SetPermissions(context.Background(), c.id, chat.PermAllow))
	c.send(c.id, "go")
	starts := tdWaitCalls(t, sink, 2, func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindCallStart && ev.Tool == "terminal"
	})
	if starts[0].Call == starts[1].Call {
		t.Fatalf("вызовы разделили ID %q", starts[0].Call)
	}
	c.must(c.svc.Stop(context.Background(), c.id))
	if got := c.ended(c.id, 1); got.State != history.TurnStopped {
		t.Fatalf("ход: %+v", got)
	}
	tdWaitEvent(t, sink, "остановка хода", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindTurnStop
	})
	tdWaitEvent(t, sink, "закрытие сервера", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindServerClose || ev.Cause == tooldiag.CauseServerClose
	})
	for _, st := range starts {
		end := tdWaitEvent(t, sink, "конец вызова "+st.Call, func(ev tooldiag.Event) bool {
			return ev.Kind == tooldiag.KindCallEnd && ev.Call == st.Call
		})
		if end.Outcome != tooldiag.OutcomeCancelled {
			t.Errorf("вызов %s при остановке хода: %+v", st.Call, end)
		}
	}
	// Команда в событиях не несутся.
	raw, err := json.Marshal(sink.all())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sleep 2") {
		t.Errorf("события несут команду: %s", raw)
	}
}
func TestToolDiagnosticsWriteLifecycle(t *testing.T) {
	t.Setenv(tooldiag.EnvGate, "1")
	sink := &tdSink{}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Calls: []codextest.AppCall{cxCall("exec-1", "write_file", `{"path":"secret-name","content":"private-body"}`)}}, codextest.Reply{Text: "Done"}),
	}}, fakeScript{}, tdOptions(sink))
	c.must(c.svc.SetPermissions(context.Background(), c.id, chat.PermAllow))
	rvtTurn(c.chtEnv, c.id, 1, "go", 0)
	var turn, id string
	var phases []tooldiag.Phase
	for _, e := range sink.all() {
		if e.Kind == tooldiag.KindCallStart {
			turn, id = e.Turn, e.Call
		}
		if e.Kind != tooldiag.KindPhaseEnd {
			continue
		}
		if id == "" || e.Call != id || e.Turn != turn || e.Outcome != tooldiag.OutcomeOK {
			t.Fatalf("этап %+v", e)
		}
		if e.Phase == tooldiag.PhaseSnapshot || e.Phase == tooldiag.PhaseAction {
			phases = append(phases, e.Phase)
		}
	}
	if len(phases) != 3 || phases[0] != "snapshot" || phases[1] != "action" || phases[2] != "snapshot" {
		t.Fatalf("этапы: %+v", sink.all())
	}
	data, err := json.Marshal(sink.all())
	if err != nil || strings.Contains(string(data), "private-body") || strings.Contains(string(data), "secret-name") {
		t.Fatal("небезопасный журнал")
	}
}
