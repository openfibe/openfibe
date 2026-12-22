package native

import (
	"context"
	"testing"
	"time"
)

func TestExpiredBeforePause(t *testing.T) {
	l := newWorkLimit(t.Context(), time.Hour)
	defer l.stop()
	l.started = time.Now().Add(-2 * time.Hour)
	l.pause()
	if l.Err() != context.DeadlineExceeded {
		t.Fatal(l.Err())
	}
}

func TestPlanBeforeAdmission(t *testing.T) {
	var notes []StreamAttempt
	e := New(Options{})
	e.acquire = func(context.Context) (func(), error) {
		if len(notes) != 1 || !notes[0].Start {
			t.Fatal(notes)
		}
		return nil, context.Canceled
	}
	_, _, ok := e.request(t.Context(), "http://local", messagesRequest{}, func(v StreamAttempt) { notes = append(notes, v) })
	if ok || len(notes) != 2 || notes[1].Uncertain || notes[1].Sent || notes[1].Err != context.Canceled {
		t.Fatal(notes)
	}
}
