package chat

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// FIFO: изменяющие вызовы получают ворота в порядке поступления, а отменённый
// ожидающий билет убирается из очереди и не блокирует следующих.
func TestWriteGateFIFOAndCancel(t *testing.T) {
	t.Parallel()
	g := &writeGate{}
	hold, ok := g.acquire(context.Background())
	if !ok {
		t.Fatal("initial acquire failed")
	}
	type got struct {
		name string
		ok   bool
	}
	results := make(chan got, 4)
	waiter := func(name string, ctx context.Context) {
		release, ok := g.acquire(ctx)
		if !ok {
			results <- got{name, false}
			return
		}
		results <- got{name, true}
		release()
	}
	ctxA, cancelA := context.WithCancel(context.Background())
	// Запускаем по одному и ждём появления билета, чтобы порядок в очереди
	// был точно a, b, c, а не порядок планирования горутин.
	waitQueued := func(want int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			g.mu.Lock()
			n := len(g.queue)
			g.mu.Unlock()
			if n == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("queue length %d, want %d", n, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	go waiter("a", ctxA)
	waitQueued(1)
	go waiter("b", context.Background())
	waitQueued(2)
	go waiter("c", context.Background())
	waitQueued(3)
	cancelA()
	// Отмена первого ожидающего не должна выпускать его: очередь снимает
	// только его билет, дальше идут b и c.
	select {
	case r := <-results:
		if r != (got{"a", false}) {
			t.Fatalf("cancelled: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for cancellation")
	}
	hold()
	for i, want := range []got{{"b", true}, {"c", true}} {
		select {
		case r := <-results:
			if r.name != want.name || !r.ok {
				t.Fatalf("result %d: got %+v want name %s", i, r, want.name)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timeout waiting for result %d (%s)", i, want.name)
		}
	}
}

// claudeSynced при параллельных вызовах не записывает меньший Synced поверх
// уже записанного большего.
func TestClaudeSyncedPersistsMax(t *testing.T) {
	t.Parallel()
	store, err := history.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess, err := store.CreateSession(context.Background(), history.Session{Repo: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	r := &turnRun{s: &Service{opts: Options{Store: store}}}
	r.cl = &claudeRun{link: history.ClaudeLink{SessionID: sess.ID, ClaudeID: "c-1"}, started: true}
	var wg sync.WaitGroup
	for id := int64(20); id >= 1; id-- {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			if err := r.claudeSynced(id); err != nil {
				t.Error(err)
			}
		}(id)
	}
	wg.Wait()
	got, ok, err := store.ClaudeLink(context.Background(), sess.ID)
	if err != nil || !ok || got.Synced != 20 {
		t.Fatalf("persisted link: %+v ok=%v err=%v", got, ok, err)
	}
	r.cl.mu.Lock()
	defer r.cl.mu.Unlock()
	if r.cl.link.Synced != 20 {
		t.Fatalf("in-memory Synced: %d", r.cl.link.Synced)
	}
}

func TestCommandAccessDuringWrite(t *testing.T) {
	for _, name := range []string{"terminal", "write_file", "edit_file"} {
		cl := new(claudeRun)
		release := cl.lockAccess(name)
		if cl.access.TryRLock() {
			t.Fatal("read during", name)
		}
		release()
		for _, read := range []string{"read_file", "explore"} {
			done := cl.lockAccess(read)
			if !cl.access.TryRLock() {
				t.Fatal("exclusive read", read)
			}
			cl.access.RUnlock()
			if cl.access.TryLock() {
				t.Fatal("write during", read)
			}
			done()
		}
	}
}

func TestCancelledCommandNeverRemembered(t *testing.T) {
	d := dialog{always: make(map[string]bool)}
	ctx := context.Background()
	request, cancel := context.WithCancel(ctx)
	cancel()
	got := Decision{Allow: true, Always: true}
	for _, pair := range [][2]context.Context{{ctx, request}, {request, ctx}} {
		if err := d.acceptCommand(pair[0], pair[1], "make", got); err != context.Canceled || d.always["make"] {
			t.Fatal("cancelled approval persisted", err)
		}
	}
	if err := d.acceptCommand(ctx, ctx, "make", got); err != nil || !d.always["make"] {
		t.Fatal("live approval lost", err)
	}
}

func TestStageApprovalHTTPDisconnect(t *testing.T) {
	for _, name := range []string{"run_stage", "terminal"} {
		t.Run(name, func(t *testing.T) {
			cl := new(claudeRun)
			r := turnRun{cl: cl}
			turn, cancelTurn := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancelTurn()
			request, cancel := context.WithCancel(turn)
			defer cancel()
			ctx := withCallIdentity(turn, "call", name, 1, request)
			release := cl.lockAccess(name)

			cancel()
			answer := make(chan Decision)
			got, wait, external := r.waitCommand(ctx, answer)
			if !external {
				t.Fatal("request not tracked")
			}

			if got.Allow || wait.Err() != context.Canceled || turn.Err() != nil {
				t.Fatal("wrong cancellation scope")
			}
			if !cl.access.TryRLock() {
				t.Fatal("read blocked")
			}
			cl.access.RUnlock()
			if !cl.access.TryLock() {
				t.Fatal("access still held after cancellation")
			}
			release()
		})
	}
}
