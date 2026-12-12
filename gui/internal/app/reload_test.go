package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/native"
)

// relStand — стенд, который отдаёт половину ответа и ждёт hold.
type relStand struct {
	first chan struct{}
	hold  chan struct{}
	once  sync.Once
}

func (st *relStand) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_, _ = io.Copy(io.Discard, r.Body)
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(format string, args ...any) {
		_, _ = fmt.Fprintf(w, "data: "+format+"\n\n", args...)
		w.(http.Flusher).Flush()
	}
	send(`{"type":"message_start","message":{"usage":{"input_tokens":10}}}`)
	send(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
	send(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello, "}}`)
	st.once.Do(func() { close(st.first) })
	select {
	case <-st.hold:
	case <-r.Context().Done():
		return
	}
	send(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"wor"}}`)
	send(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ld"}}`)
	send(`{"type":"content_block_stop","index":0}`)
	send(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`)
	send(`{"type":"message_stop"}`)
}

func relGitRepo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

// relOpen — ядро на временных путях, профиль default_local смотрит на url.
func relOpen(t *testing.T, url string) *Core {
	t.Helper()
	dir := t.TempDir()
	global := filepath.Join(dir, "global")
	if err := os.MkdirAll(global, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: " + url + "\n    model: m\n"
	if err := os.WriteFile(filepath.Join(global, "profiles.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	core, err := Open(context.Background(), Paths{Sessions: filepath.Join(dir, "sessions.db"), Journal: filepath.Join(dir, "journal.db"),
		GlobalDir: global, Home: filepath.Join(dir, "home"), Snapshots: filepath.Join(dir, "snapshots")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })
	return core
}

// relEvent — пересланное событие в том виде, в каком его читает окно.
type relEvent struct {
	Seq     uint64
	Kind    string
	Delta   *native.StreamEvent
	Message *struct {
		Role    string
		Content json.RawMessage
	}
	Turn *struct{ State string }
}

// Окно перезагрузили посреди ответа: снимок Open и события новее его Seq дают
// весь текст ровно один раз, и законченное сообщение приходит один раз.
func TestReloadMidAnswerKeepsTextOnce(t *testing.T) {
	stand := &relStand{first: make(chan struct{}), hold: make(chan struct{})}
	srv := httptest.NewServer(stand)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	core := relOpen(t, srv.URL)

	var mu sync.Mutex
	var got []relEvent
	stop := Forward(core.Chat, func(raw json.RawMessage) {
		var ev relEvent
		if err := json.Unmarshal(raw, &ev); err != nil {
			t.Errorf("event: %v", err)
		}
		mu.Lock()
		got = append(got, ev)
		mu.Unlock()
	})
	defer stop()
	waitFor := func(what string, ok func([]relEvent) bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			done := ok(got)
			mu.Unlock()
			if done {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("no %s", what)
	}

	ctx := context.Background()
	x, err := core.Chat.Create(ctx, relGitRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Chat.Send(ctx, x.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	<-stand.first
	waitFor("first delta", func(evs []relEvent) bool {
		for _, ev := range evs {
			if ev.Kind == string(chat.EventDelta) {
				return true
			}
		}
		return false
	})

	// Перезагрузка: окно берёт снимок, ответ продолжает приходить.
	st, err := core.Chat.Open(ctx, x.ID)
	if err != nil {
		t.Fatal(err)
	}
	close(stand.hold)
	waitFor("finished turn", func(evs []relEvent) bool {
		for _, ev := range evs {
			if ev.Kind == string(chat.EventTurn) && ev.Turn != nil && ev.Turn.State != "running" {
				return true
			}
		}
		return false
	})

	var text strings.Builder
	for _, p := range st.Partial {
		if p.Kind == native.StreamText && p.Index == 0 {
			text.WriteString(p.Text)
		}
	}
	var finals []string
	mu.Lock()
	defer mu.Unlock()
	for _, ev := range got {
		if ev.Seq <= st.Seq {
			continue
		}
		switch {
		case ev.Kind == string(chat.EventDelta) && ev.Delta.Kind == native.StreamText:
			text.WriteString(ev.Delta.Text)
		case ev.Kind == string(chat.EventMessage) && ev.Message.Role == "assistant":
			var blocks []struct{ Type, Text string }
			if err := json.Unmarshal(ev.Message.Content, &blocks); err != nil {
				t.Fatal(err)
			}
			for _, b := range blocks {
				if b.Type == "text" {
					finals = append(finals, b.Text)
				}
			}
		}
	}
	if text.String() != "Hello, world" {
		t.Fatalf("streamed text after reload = %q, want %q", text.String(), "Hello, world")
	}
	if len(finals) != 1 || finals[0] != "Hello, world" {
		t.Fatalf("finished replies after reload = %q", finals)
	}
	for i := 1; i < len(got); i++ {
		if got[i].Seq != got[i-1].Seq+1 {
			t.Fatalf("Seq jumps from %d to %d", got[i-1].Seq, got[i].Seq)
		}
	}
}

// Ядро приложения всегда получает движок роя (D-075, follow-up 6): в проекте с
// go.mod прогон предлагается, а не отказывается словами «рой не настроен».
func TestOpenPassesSwarmEngine(t *testing.T) {
	core := relOpen(t, "http://127.0.0.1:1")
	repo := relGitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module x\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "go.mod"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "-m", "mod"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	ctx := context.Background()
	x, err := core.Chat.Create(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	r, err := core.Chat.ProposeSwarm(ctx, x.ID, "fix the limiter")
	if err != nil {
		t.Fatalf("ProposeSwarm: %v", err)
	}
	if r.ID == 0 {
		t.Fatalf("run = %+v", r)
	}
}
