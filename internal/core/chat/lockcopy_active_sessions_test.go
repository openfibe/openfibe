package chat_test

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
)

// Замок копии блокирует повторный захват того же корня до unlock.
func TestLockCopyBlocksSameRootUntilUnlock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := chtNew(t, chtNewStand(t, chtSteps(chtText("ok"))), nil)
	unlock, err := e.svc.LockCopy(ctx, e.root)
	if err != nil {
		t.Fatalf("first lock copy: %v", err)
	}
	if unlock == nil {
		t.Fatal("first lock copy returned a nil unlock")
	}

	// Другой корень не блокируется, пока первый удерживается.
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	otherDone := make(chan struct {
		unlock func()
		err    error
	}, 1)
	go func() {
		u, err := e.svc.LockCopy(ctx, other)
		otherDone <- struct {
			unlock func()
			err    error
		}{unlock: u, err: err}
	}()
	select {
	case res := <-otherDone:
		if res.err != nil {
			t.Fatalf("lock copy of a different root: %v", res.err)
		}
		if res.unlock == nil {
			t.Fatal("lock copy of a different root returned a nil unlock")
		}
		res.unlock()
	case <-time.After(5 * time.Second):
		t.Fatal("lock copy of a different root blocked while another root was held")
	}

	// Тот же корень со слешом в конце ждёт unlock первого.
	acquired := make(chan func(), 1)
	errCh := make(chan error, 1)
	go func() {
		u, err := e.svc.LockCopy(ctx, e.root+string(filepath.Separator))
		if err != nil {
			errCh <- err
			return
		}
		acquired <- u
	}()
	select {
	case u := <-acquired:
		if u != nil {
			u()
		}
		t.Fatal("second lock copy acquired while the first was held")
	case err := <-errCh:
		t.Fatalf("second lock copy while the first was held: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	unlock()
	select {
	case u := <-acquired:
		if u == nil {
			t.Fatal("second lock copy returned a nil unlock")
		}
		u()
	case err := <-errCh:
		t.Fatalf("second lock copy after unlock: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("second lock copy did not proceed after unlock")
	}

	// Отмена контекста во время ожидания возвращает context.Canceled.
	unlock, err = e.svc.LockCopy(ctx, e.root)
	if err != nil {
		t.Fatalf("lock copy before cancellation check: %v", err)
	}
	waitCtx, cancel := context.WithCancel(ctx)
	waitErr := make(chan error, 1)
	go func() {
		_, err := e.svc.LockCopy(waitCtx, e.root)
		waitErr <- err
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case err := <-waitErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled lock copy error = %v, want context canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled lock copy did not return")
	}
	unlock()
}

// Активные сессии — те, у кого идёт ход, в отсортированном порядке.
func TestActiveSessionsDuringTurns(t *testing.T) {
	t.Parallel()
	hold1 := make(chan struct{})
	hold2 := make(chan struct{})
	holds := []chan struct{}{hold1, hold2}
	st := chtNewStand(t, func(n int, _ chtRequest) chtReply {
		if n < len(holds) {
			return chtReply{blocks: []string{`{"type":"text","text":"waiting"}`}, hold: holds[n]}
		}
		return chtText("done")
	})
	e := chtNew(t, st, nil)
	if got := e.svc.ActiveSessions(); len(got) != 0 {
		t.Fatalf("active sessions before turns = %v, want none", got)
	}

	id1 := e.create()
	e.send(id1, "first")
	e.wait(id1, 1, "first reply part", func(ev chat.Event) bool {
		return ev.Kind == chat.EventDelta && ev.Delta.Text != ""
	})
	id2 := e.create()
	e.send(id2, "second")
	e.wait(id2, 1, "second reply part", func(ev chat.Event) bool {
		return ev.Kind == chat.EventDelta && ev.Delta.Text != ""
	})

	want := []string{id1, id2}
	slices.Sort(want)
	if got := e.svc.ActiveSessions(); !slices.Equal(got, want) {
		t.Fatalf("active sessions during turns = %v, want %v", got, want)
	}

	close(hold1)
	close(hold2)
	e.ended(id1, 1)
	e.ended(id2, 1)
	deadline := time.Now().Add(chtWait)
	for len(e.svc.ActiveSessions()) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("active sessions after turns = %v, want none", e.svc.ActiveSessions())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
