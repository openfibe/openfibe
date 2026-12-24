package chat

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/mcpserve"
)

func TestCodexWaitingDoesNotLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cl := &claudeRun{program: "codex", recorded: map[string]int64{}}
		cl.cond = sync.NewCond(&cl.mu)
		r := &turnRun{cl: cl, ctx: t.Context(), s: &Service{}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan mcpserve.Result, 1)
		go func() { done <- r.mcpCall(ctx, mcpserve.Call{Name: "write_file", ToolUseID: "exec-missing"}) }()
		synctest.Wait()
		if !cl.access.TryRLock() {
			t.Fatal("blocked reads")
		}
		cl.access.RUnlock()
		probe, stop := context.WithCancel(t.Context())
		defer stop()
		start := time.Now()
		release, ok := cl.acquireWrite(probe)
		if !ok || time.Since(start) != 0 {
			t.Fatal("blocked writes")
		}
		release()
		cancel()
		if !(<-done).IsError {
			t.Fatal("unregistered call accepted")
		}
	})
}

func TestCodexRegistration(t *testing.T) {
	for _, scenario := range []string{"late", "disconnect", "stop", "unknown", "boundary", "atBoundary", "cancelRegistered", "claude"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				turn, stop := context.WithCancel(t.Context())
				defer stop()
				request, cancel := context.WithCancel(context.WithoutCancel(turn))
				defer cancel()
				cl := &claudeRun{program: "codex", recorded: map[string]int64{}, answered: map[string]bool{}}
				if scenario == "claude" {
					cl.program = "claude"
				}
				cl.cond = sync.NewCond(&cl.mu)
				r := &turnRun{cl: cl, ctx: turn}
				start := time.Now()
				done := make(chan int64, 1)
				go func() {
					id, ok := r.claudeRecorded(request, "exec-1")
					if ok != (id != 0) {
						t.Error("inconsistent registration")
					}
					done <- id
				}()
				synctest.Wait()
				cl.registerCalls(history.Message{ID: 1, Content: []byte(`[{"type":"tool_use","id":"exec-other","name":"terminal","input":{}}]`)})
				want, delay := int64(0), time.Second
				switch scenario {
				case "late":
					delay = 10 * time.Second
					time.Sleep(delay)
					want = 42
					cl.registerCalls(history.Message{ID: want, Content: []byte(`[{"type":"tool_use","id":"exec-1","name":"terminal","input":{}}]`)})
				case "disconnect":
					time.Sleep(delay)
					cancel()
				case "stop":
					time.Sleep(delay)
					stop()
				case "boundary", "atBoundary", "cancelRegistered":
					delay = time.Minute
					time.AfterFunc(delay-time.Second, func() {
						cl.mu.Lock()
						cl.recorded["exec-1"] = 42
						cl.registeredAt = map[string]time.Time{"exec-1": time.Now()}
						time.Sleep(time.Second)
						if scenario == "atBoundary" {
							cl.registeredAt["exec-1"] = time.Now()
						}
						if scenario == "cancelRegistered" {
							cancel()
						}
						cl.cond.Broadcast()
						cl.mu.Unlock()
					})
					if scenario == "boundary" {
						want = 42
					}
				case "unknown":
					delay = time.Minute
				case "claude":
					delay = 2 * claudeRecordWait
				}
				if got := <-done; got != want || time.Since(start) != delay {
					t.Fatalf("id %d after %s, want %d after %s", got, time.Since(start), want, delay)
				}
			})
		})
	}
}
