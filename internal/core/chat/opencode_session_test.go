package chat_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native"
)

// Сценарии opencode-go «Номер сессии в запросах к OpenCode» для диалога:
// номер — идентификатор диалога из истории. Сети нет: хост opencode.ai
// подменяет ocRT (design §6).

const ocGoBaseURL = "https://opencode.ai/inference/go/anthropic"

// ocRT — подменяет хост opencode.ai: записывает запросы и отдаёт ответы по очереди.
type ocRT struct {
	mu      sync.Mutex
	heads   []http.Header
	bodies  []map[string]any
	replies []string // тела потоков; исчерпаны — ocText
	served  int
}

func (rt *ocRT) RoundTrip(req *http.Request) (*http.Response, error) {
	raw, _ := io.ReadAll(req.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	rt.mu.Lock()
	rt.heads = append(rt.heads, req.Header.Clone())
	rt.bodies = append(rt.bodies, body)
	data, n := ocText("answer"), rt.served
	rt.served++
	if n < len(rt.replies) {
		data = rt.replies[n]
	}
	rt.mu.Unlock()
	return &http.Response{StatusCode: 200,
		Header: http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:   io.NopCloser(strings.NewReader(data)), Request: req}, nil
}

func (rt *ocRT) sessions() []string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make([]string, len(rt.heads))
	for i, h := range rt.heads {
		out[i] = h.Get("x-opencode-session")
	}
	return out
}

// ocText — поток anthropic с текстовым ответом.
func ocText(text string) string {
	return ocStream([]string{fmt.Sprintf(`{"type":"text","text":%q}`, text)}, "end_turn")
}

// ocStream — поток anthropic из блоков и причины остановки.
func ocStream(blocks []string, stop string) string {
	var b strings.Builder
	b.WriteString("data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":5}}}\n\n")
	for i, blk := range blocks {
		var x struct {
			Type, ID, Name, Text string
			Input                json.RawMessage
		}
		_ = json.Unmarshal([]byte(blk), &x)
		switch x.Type {
		case "text":
			v, _ := json.Marshal(x.Text)
			fmt.Fprintf(&b, "data: {\"type\":\"content_block_start\",\"index\":%d,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n", i)
			fmt.Fprintf(&b, "data: {\"type\":\"content_block_delta\",\"index\":%d,\"delta\":{\"type\":\"text_delta\",\"text\":%s}}\n\n", i, v)
		case "tool_use":
			fmt.Fprintf(&b, "data: {\"type\":\"content_block_start\",\"index\":%d,\"content_block\":{\"type\":\"tool_use\",\"id\":%q,\"name\":%q,\"input\":{}}}\n\n", i, x.ID, x.Name)
			pj, _ := json.Marshal(string(x.Input))
			fmt.Fprintf(&b, "data: {\"type\":\"content_block_delta\",\"index\":%d,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":%s}}\n\n", i, pj)
		}
	}
	fmt.Fprintf(&b, "data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":%q},\"usage\":{\"output_tokens\":3}}\n\n", stop)
	b.WriteString("data: {\"type\":\"message_stop\"}\n\n")
	return b.String()
}

// ocEnv — диалог с профилем oc на адресе OpenCode Go; клиент — поверх ocRT.
func ocEnv(t *testing.T, rt *ocRT) *chtEnv {
	t.Helper()
	e := chtNew(t, chtNewStand(t, chtSteps(chtText("local"))), func(o *chat.Options) {
		o.Client = native.NewStreamClient(native.StreamOptions{HTTPClient: &http.Client{Transport: rt},
			RetryDelays: []time.Duration{}, Version: "v0.3.0"})
	})
	e.load = func(string) (*config.Config, error) {
		return &config.Config{DefaultLocal: "local", Profiles: map[string]config.Profile{
			"local": {Kind: config.KindLocalStand, BaseURL: e.stand.url, Model: "qwen-test"},
			"oc":    {Kind: config.KindAPI, Format: config.FormatAnthropic, BaseURL: ocGoBaseURL, Model: "glm-5.3", Lane: config.LaneFree},
		}}, nil
	}
	e.restart()
	return e
}

// «Ходы одного диалога»: вызов инструмента, ответ, второй ход после перезапуска —
// все запросы несут один и тот же номер.
func TestOCGoDialogueTurns(t *testing.T) {
	t.Parallel()
	rt := &ocRT{replies: []string{
		ocStream([]string{`{"type":"tool_use","id":"t1","name":"read_file","input":{"path":"a.go"}}`}, "tool_use"),
		ocText("done"),
	}}
	e := ocEnv(t, rt)
	e.write("a.go", "package a\n")
	id := e.create()
	e.must(e.svc.SetModel(e.t.Context(), id, "oc"))
	e.send(id, "read a.go")
	if turn := e.ended(id, 1); turn.State != "done" {
		t.Fatalf("ход 1: %s %s", turn.State, turn.Reason)
	}
	e.restart() // приложение перед вторым сообщением перезапускалось
	e.send(id, "again")
	if turn := e.ended(id, 2); turn.State != "done" {
		t.Fatalf("ход 2: %s %s", turn.State, turn.Reason)
	}
	for i, s := range rt.sessions() {
		if s != id {
			t.Fatalf("запрос %d: номер %q, ожидался %q", i+1, s, id)
		}
	}
}

// «Два диалога»: значения номеров различаются.
func TestOCGoTwoDialogues(t *testing.T) {
	t.Parallel()
	rt := &ocRT{}
	e := ocEnv(t, rt)
	id1, id2 := e.create(), e.create()
	e.must(e.svc.SetModel(e.t.Context(), id1, "oc"))
	e.must(e.svc.SetModel(e.t.Context(), id2, "oc"))
	e.send(id1, "one")
	e.ended(id1, 1)
	e.send(id2, "two")
	e.ended(id2, 1)
	sessions := rt.sessions()
	if len(sessions) != 2 {
		t.Fatalf("запросов %d", len(sessions))
	}
	if sessions[0] != id1 || sessions[1] != id2 || sessions[0] == sessions[1] {
		t.Fatalf("номера %v при диалогах %s и %s", sessions, id1, id2)
	}
}

// «Сжатие диалога»: запрос сводки несёт тот же номер, что и ходы.
func TestOCGoCompaction(t *testing.T) {
	t.Parallel()
	rt := &ocRT{}
	e := ocEnv(t, rt)
	id := e.create()
	e.must(e.svc.SetModel(e.t.Context(), id, "oc"))
	for i := 1; i <= 5; i++ {
		e.send(id, fmt.Sprintf("question %d", i))
		e.ended(id, i)
	}
	e.must(e.svc.Compact(e.t.Context(), id))
	summaries := 0
	for i, b := range rt.bodies {
		if _, withTools := b["tools"]; withTools {
			continue // запрос хода, не сводка
		}
		summaries++
		if s := rt.sessions()[i]; s != id {
			t.Fatalf("запрос сводки %d: номер %q, ожидался %q", i+1, s, id)
		}
	}
	if summaries == 0 {
		t.Fatal("запроса сводки не было")
	}
}

// «Содержание номера»: номер диалога — его случайный идентификатор из истории.
func TestOCGoSessionContent(t *testing.T) {
	t.Parallel()
	rt := &ocRT{}
	e := ocEnv(t, rt)
	id := e.create()
	e.must(e.svc.SetModel(e.t.Context(), id, "oc"))
	e.send(id, "hello")
	e.ended(id, 1)
	s := rt.sessions()[0]
	if s != id || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(s) {
		t.Fatalf("номер %q при диалоге %s", s, id)
	}
}
