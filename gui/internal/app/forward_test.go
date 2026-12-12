package app

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// fwdSub — подписка, события которой посылает тест.
type fwdSub struct {
	mu        sync.Mutex
	fn        func(chat.Event)
	cancelled bool
}

func (s *fwdSub) Subscribe(fn func(chat.Event)) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fn = fn
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.cancelled = true
	}
}

func (s *fwdSub) send(ev chat.Event) {
	s.mu.Lock()
	fn := s.fn
	s.mu.Unlock()
	fn(ev)
}

// fwdSink копит пересланное; gate, пока не закрыт, держит отправку.
type fwdSink struct {
	mu   sync.Mutex
	got  []json.RawMessage
	gate chan struct{}
}

func (k *fwdSink) emit(raw json.RawMessage) {
	if k.gate != nil {
		<-k.gate
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.got = append(k.got, raw)
}

func (k *fwdSink) events(t *testing.T) []map[string]any {
	t.Helper()
	k.mu.Lock()
	defer k.mu.Unlock()
	out := make([]map[string]any, 0, len(k.got))
	for _, raw := range k.got {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("forwarded event is not JSON: %v: %s", err, raw)
		}
		out = append(out, m)
	}
	return out
}

func (k *fwdSink) wait(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		k.mu.Lock()
		got := len(k.got)
		k.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("forwarded %d events, want %d", len(k.got), n)
}

// Колбэк сервиса не ждёт окна: отправка задержана, а тысяча событий принята
// быстро и потом пришла по порядку.
func TestForwardKeepsOrderWithoutBlocking(t *testing.T) {
	sub := &fwdSub{}
	sink := &fwdSink{gate: make(chan struct{})}
	stop := Forward(sub, sink.emit)
	defer stop()
	done := make(chan struct{})
	go func() {
		for i := 1; i <= 1000; i++ {
			sub.send(chat.Event{SessionID: "s", Seq: uint64(i), Kind: chat.EventDelta})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("subscriber callback waited for the window")
	}
	close(sink.gate)
	sink.wait(t, 1000)
	for i, m := range sink.events(t) {
		if m["Seq"] != float64(i+1) || m["SessionID"] != "s" || m["Kind"] != "delta" {
			t.Fatalf("event %d = %v", i, m)
		}
	}
}

// Событие кодируется в момент рассылки: поздняя правка того, на что оно
// указывает, в окно не попадает.
func TestForwardEncodesAtSend(t *testing.T) {
	sub := &fwdSub{}
	sink := &fwdSink{gate: make(chan struct{})}
	stop := Forward(sub, sink.emit)
	defer stop()
	x := history.Session{ID: "s", Title: "before"}
	sub.send(chat.Event{SessionID: "s", Seq: 1, Kind: chat.EventSession, Session: &x})
	x.Title = "after"
	close(sink.gate)
	sink.wait(t, 1)
	got := sink.events(t)[0]["Session"].(map[string]any)["Title"]
	if got != "before" {
		t.Fatalf("Session.Title = %v, want the value at send time", got)
	}
}

// Событие, которое не кодируется, становится событием error того же диалога и
// номера, а следующие идут дальше.
func TestForwardReplacesUnencodableEvent(t *testing.T) {
	sub := &fwdSub{}
	sink := &fwdSink{}
	stop := Forward(sub, sink.emit)
	defer stop()
	bad := history.Message{ID: 1, Content: json.RawMessage("{")}
	sub.send(chat.Event{SessionID: "s", Seq: 7, Kind: chat.EventMessage, Message: &bad})
	sub.send(chat.Event{SessionID: "s", Seq: 8, Kind: chat.EventTurn})
	sink.wait(t, 2)
	evs := sink.events(t)
	if evs[0]["Kind"] != "error" || evs[0]["SessionID"] != "s" || evs[0]["Seq"] != float64(7) || evs[0]["Notice"] == "" {
		t.Fatalf("replacement = %v", evs[0])
	}
	if evs[1]["Kind"] != "turn" || evs[1]["Seq"] != float64(8) {
		t.Fatalf("next event = %v", evs[1])
	}
}

// stop отписывается, досылает принятое и больше ничего не шлёт.
func TestForwardStopFlushes(t *testing.T) {
	sub := &fwdSub{}
	sink := &fwdSink{}
	slow := func(raw json.RawMessage) { time.Sleep(time.Millisecond); sink.emit(raw) }
	stop := Forward(sub, slow)
	for i := 1; i <= 50; i++ {
		sub.send(chat.Event{SessionID: "s", Seq: uint64(i), Kind: chat.EventDelta})
	}
	stop()
	stop()
	if n := len(sink.events(t)); n != 50 {
		t.Fatalf("forwarded %d events before stop, want 50", n)
	}
	if !sub.cancelled {
		t.Fatal("stop did not cancel the subscription")
	}
	sub.send(chat.Event{SessionID: "s", Seq: 51, Kind: chat.EventDelta})
	time.Sleep(20 * time.Millisecond)
	if n := len(sink.events(t)); n != 50 {
		t.Fatalf("forwarded %d events after stop", n)
	}
}
