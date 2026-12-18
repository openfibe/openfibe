// Диагностика отмен инструментов (diagnose-tool-context-cancellation): узкий
// интерфейс приёма типизированных событий подключается конструктором StartDiag.
// Эти тесты фиксируют контракт mcpserve: безопасный локальный ID вызова на входе,
// имя инструмента из известных, отдельные категории отмены и отсутствие разрыва
// при обычном завершении HTTP-запроса.
package mcpserve

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/snapshot"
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

// tdWait ждёт событие, подходящее под pred; иначе падает через предел.
func tdWait(t *testing.T, s *tdSink, what string, pred func(tooldiag.Event) bool) tooldiag.Event {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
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

func tdStartDiag(t *testing.T, ctx context.Context, turn string, h Handler, sink *tdSink) *Server {
	t.Helper()
	srv, err := StartDiag(ctx, []Tool{echo}, h, turn, sink)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

func tdCallBody(name, meta string) string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":{}` + meta + "}}"
}

// Сценарий «Параллельные вызовы»: у каждого вызова свой безопасный ID, начало
// каждого этапа доступно до его завершения, ход и имя инструмента видны.
func TestMcpDiagnosticsParallelCalls(t *testing.T) {
	sink := &tdSink{}
	var mu sync.Mutex
	entered := 0
	both := make(chan struct{})
	srv := tdStartDiag(t, context.Background(), "turn-1", func(ctx context.Context, c Call) Result {
		mu.Lock()
		entered++
		if entered == 2 {
			close(both)
		}
		mu.Unlock()
		select {
		case <-both:
		case <-time.After(5 * time.Second):
		}
		return Result{Content: "ok"}
	}, sink)
	for range 2 {
		go func() {
			req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(tdCallBody("echo", "")))
			if err != nil {
				t.Error(err)
				return
			}
			req.Header.Set("Authorization", "Bearer "+srv.Token)
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
		}()
	}
	starts := make([]tooldiag.Event, 0, 2)
	deadline := time.Now().Add(5 * time.Second)
	for len(starts) < 2 {
		for _, ev := range sink.all() {
			if ev.Kind == tooldiag.KindCallStart && len(starts) < 2 && !sameEvent(starts, ev) {
				starts = append(starts, ev)
			}
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("два начала вызова не видны: %+v", sink.all())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if starts[0].Call == starts[1].Call {
		t.Errorf("вызовы разделили ID %q: %+v", starts[0].Call, sink.all())
	}
	for _, st := range starts {
		if st.Turn != "turn-1" || st.Tool != "echo" || st.Call == "" {
			t.Errorf("начало вызова: %+v", st)
		}
		if st.At.Location() != time.UTC {
			t.Errorf("время %v не UTC", st.At)
		}
		end := tdWait(t, sink, "конец вызова "+st.Call, func(ev tooldiag.Event) bool {
			return ev.Kind == tooldiag.KindCallEnd && ev.Call == st.Call
		})
		if end.Outcome != tooldiag.OutcomeOK {
			t.Errorf("конец вызова %s: %+v", st.Call, end)
		}
		// Начало этапа публикуется до его завершения.
		order := sink.all()
		si, ei := -1, -1
		for i, ev := range order {
			if ev.Call == st.Call && ev.Kind == tooldiag.KindCallStart {
				si = i
			}
			if ev.Call == st.Call && ev.Kind == tooldiag.KindCallEnd {
				ei = i
			}
		}
		if si < 0 || ei < 0 || si > ei {
			t.Errorf("вызов %s: начало %d не раньше конца %d", st.Call, si, ei)
		}
	}
}

func sameEvent(evs []tooldiag.Event, ev tooldiag.Event) bool {
	for _, x := range evs {
		if x.Call == ev.Call && x.Kind == ev.Kind {
			return true
		}
	}
	return false
}

// Обычное завершение HTTP тоже снимает контекст запроса: это не разрыв соединения
// и не отмена — у вызова один конец с успехом и هیچ события отмены.
func TestMcpDiagnosticsNormalEndIsNotBreak(t *testing.T) {
	sink := &tdSink{}
	srv := tdStartDiag(t, context.Background(), "turn-1", func(ctx context.Context, c Call) Result {
		return Result{Content: "ok"}
	}, sink)
	post(t, srv, srv.Token, tdCallBody("echo", ""))
	time.Sleep(300 * time.Millisecond) // отмена после возврата обработчика не классифицируется
	for _, ev := range sink.all() {
		if ev.Kind == tooldiag.KindCancel {
			t.Errorf("обычное завершение HTTP названо отменой: %+v", sink.all())
		}
	}
	tdWait(t, sink, "конец вызова", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindCallEnd && ev.Outcome == tooldiag.OutcomeOK
	})
}

// Сценарий «Отмена запроса»: клиент ушёл во время вызова — видна отмена запроса,
// исход вызова отменён; ход при этом остаётся активным, тайм-аут клиента не утверждается.
func TestMcpDiagnosticsClientCancel(t *testing.T) {
	sink := &tdSink{}
	entered := make(chan struct{})
	srv := tdStartDiag(t, context.Background(), "turn-1", func(ctx context.Context, c Call) Result {
		close(entered)
		<-ctx.Done()
		return Result{Content: "late"}
	}, sink)
	req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(tdCallBody("echo", "")))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.Token)
	reqCtx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(reqCtx)
	go func() {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-entered
	cancel()
	tdWait(t, sink, "отмена запроса", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindCancel && ev.Cause == tooldiag.CauseRequest
	})
	end := tdWait(t, sink, "конец вызова", func(ev tooldiag.Event) bool { return ev.Kind == tooldiag.KindCallEnd })
	if end.Outcome != tooldiag.OutcomeCancelled {
		t.Errorf("конец вызова: %+v", end)
	}
}

// Сценарий «Истечение срока»: срок контекста истёк — это отдельная категория,
// не явная отмена запроса.
func TestMcpDiagnosticsDeadline(t *testing.T) {
	sink := &tdSink{}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	srv := tdStartDiag(t, ctx, "turn-1", func(ctx context.Context, c Call) Result {
		<-ctx.Done()
		return Result{Content: "late"}
	}, sink)
	go func() {
		req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(tdCallBody("echo", "")))
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+srv.Token)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	tdWait(t, sink, "истечение срока", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindCancel && ev.Cause == tooldiag.CauseDeadline
	})
	end := tdWait(t, sink, "конец вызова", func(ev tooldiag.Event) bool { return ev.Kind == tooldiag.KindCallEnd })
	if end.Outcome != tooldiag.OutcomeCancelled {
		t.Errorf("конец вызова: %+v", end)
	}
}

// Закрытие сервера — отдельная категория наблюдения.
func TestMcpDiagnosticsServerClose(t *testing.T) {
	sink := &tdSink{}
	entered := make(chan struct{})
	srv := tdStartDiag(t, context.Background(), "turn-1", func(ctx context.Context, c Call) Result {
		close(entered)
		<-ctx.Done()
		return Result{Content: "late"}
	}, sink)
	go func() {
		req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(tdCallBody("echo", "")))
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+srv.Token)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-entered
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	tdWait(t, sink, "закрытие сервера", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindServerClose || ev.Cause == tooldiag.CauseServerClose
	})
	end := tdWait(t, sink, "конец вызова", func(ev tooldiag.Event) bool { return ev.Kind == tooldiag.KindCallEnd })
	if end.Outcome != tooldiag.OutcomeCancelled {
		t.Errorf("конец вызова: %+v", end)
	}
}

// Безопасные поля: имя инструмента ограничено известными именами, сырой номер
// вызова клиента в события не попадает — только локальный ID.
func TestMcpDiagnosticsSafeFields(t *testing.T) {
	sink := &tdSink{}
	srv := tdStartDiag(t, context.Background(), "turn-1", func(ctx context.Context, c Call) Result {
		return Result{Content: "ok"}
	}, sink)
	body := tdCallBody("drop_table", `,"_meta":{"callId":"raw-secret-call-id"}`)
	post(t, srv, srv.Token, body)
	tdWait(t, sink, "конец вызова", func(ev tooldiag.Event) bool { return ev.Kind == tooldiag.KindCallEnd })
	time.Sleep(100 * time.Millisecond)
	raw, err := json.Marshal(sink.all())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"drop_table", "raw-secret-call-id"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("события несут %q: %s", bad, raw)
		}
	}
}

// Локальный ID вызова и ID хода доходят до обработчика через контекст:
// их можно передать до снимка.
func TestMcpDiagnosticsCallIDReachesHandler(t *testing.T) {
	sink := &tdSink{}
	var turn, call string
	srv := tdStartDiag(t, context.Background(), "turn-1", func(ctx context.Context, c Call) Result {
		turn, call = tooldiag.CallOf(ctx)
		return Result{Content: "ok"}
	}, sink)
	post(t, srv, srv.Token, tdCallBody("echo", ""))
	tdWait(t, sink, "конец вызова", func(ev tooldiag.Event) bool { return ev.Kind == tooldiag.KindCallEnd })
	if turn != "turn-1" || call == "" {
		t.Errorf("обработчик получил ход %q вызов %q", turn, call)
	}
	start := tdWait(t, sink, "начало вызова", func(ev tooldiag.Event) bool {
		return ev.Kind == tooldiag.KindCallStart && ev.Call == call
	})
	if start.Turn != "turn-1" {
		t.Errorf("начало вызова без хода: %+v", start)
	}
}

// Блокируем первый снимок до появления второго вызова.
type heldSnapshot struct {
	*tdSink
	release chan struct{}
	once    sync.Once
}

func (h *heldSnapshot) Emit(e tooldiag.Event) {
	h.tdSink.Emit(e)
	if e.Kind == tooldiag.KindPhaseStart && e.Phase == tooldiag.PhaseExcludes {
		h.once.Do(func() { <-h.release })
	}
}

func TestMcpDiagnosticsCancelWhileReadingRules(t *testing.T) {
	sink := &heldSnapshot{tdSink: &tdSink{}, release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(sink.release) })
	repo, err := snapshot.OpenDiag(t.Context(), t.TempDir(), t.TempDir(), sink)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(ctx context.Context, c Call) Result {
		if _, err := repo.Take(ctx, "", nil); err != nil {
			return Result{IsError: true}
		}
		done := tooldiag.Begin(ctx, sink, tooldiag.PhaseAction)
		done(tooldiag.OutcomeOK)
		return Result{Content: "ok"}
	}
	srv, err := StartDiag(t.Context(), []Tool{echo}, execute, "test-turn", sink)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	invoke := func(ctx context.Context) <-chan Result {
		done := make(chan Result, 1)
		go func() { done <- srv.call(ctx, Call{Name: "echo"}) }()
		return done
	}
	first := invoke(ctx)
	start := tdWait(t, sink.tdSink, "правила", func(e tooldiag.Event) bool { return e.Phase == "excludes" && e.Kind == "phase_start" })
	second := invoke(t.Context())
	tdWait(t, sink.tdSink, "ожидание", func(e tooldiag.Event) bool { return e.Call != start.Call && e.Phase == "repo_lock" })
	cancel()
	release()
	if !(<-first).IsError || (<-second).Content != "ok" || (<-invoke(t.Context())).Content != "ok" {
		t.Fatal("нарушена изоляция запросов")
	}
	for _, e := range sink.all() {
		if e.Call == start.Call && e.Phase == "action" {
			t.Fatal("действие отменённого запроса запущено")
		}
	}
}
