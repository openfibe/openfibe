package scheduler_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/openfibe/openfibe/internal/core/scheduler"
)

func TestStandRotationAndResize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := scheduler.New()
		ctx := context.Background()
		take := func(key string) func() {
			release, err := s.Acquire(ctx, key, "A", func() { t.Fatal("unexpected wait") })
			if err != nil {
				t.Fatal(err)
			}
			return release
		}
		first := take("x")
		take("y")()
		type grant struct {
			name    string
			release func()
		}
		got := make(chan grant, 4)
		for _, name := range []string{"A1", "A2", "B1", "B2"} {
			queued := make(chan struct{})
			go func() {
				release, err := s.Acquire(ctx, "x", name[:1], func() {
					s.SetLimit("y", 1)
					close(queued)
				})
				if err != nil {
					t.Error(err)
					return
				}
				got <- grant{name, release}
			}()
			<-queued
		}
		next := func(want string) func() {
			g := <-got
			if g.name != want {
				t.Fatalf("got %s, want %s", g.name, want)
			}
			return g.release
		}
		s.SetLimit("x", 2)
		second := next("B1")
		s.SetLimit("x", 0)
		first()
		first()
		synctest.Wait()
		if len(got) != 0 {
			t.Fatal("admission above reduced limit")
		}
		second()
		next("A1")()
		next("B2")()
		next("A2")()
	})
}

func TestCancelledBeforeDispatch(t *testing.T) {
	s := scheduler.New()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hold, err := s.Acquire(ctx, "x", "A", nil)
	if err != nil {
		t.Fatal(err)
	}
	release, err := s.Acquire(ctx, "x", "B", func() { cancel(); hold() })
	if release != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected admission or error: %v", err)
	}
}
