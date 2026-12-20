package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// Тесты потокового клиента (change add-gui, design §4.1). Хелперы — с префиксом stc.

// stcServer отдаёт ответы по очереди; последний повторяется.
type stcServer struct {
	mu      sync.Mutex
	bodies  []map[string]any
	headers []http.Header
	paths   []string
	replies []http.HandlerFunc
}

func stcNew(t *testing.T, replies ...http.HandlerFunc) (*stcServer, string) {
	t.Helper()
	s := &stcServer{replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		i := len(s.bodies)
		s.bodies = append(s.bodies, body)
		s.headers = append(s.headers, r.Header.Clone())
		s.paths = append(s.paths, r.URL.Path)
		s.mu.Unlock()
		if i >= len(s.replies) {
			i = len(s.replies) - 1
		}
		s.replies[i](w, r)
	}))
	t.Cleanup(srv.Close)
	return s, srv.URL
}

func (s *stcServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

func stcSSE(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, body)
	}
}

func stcStatus(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
}

func stcEvent(name, data string) string { return "event: " + name + "\ndata: " + data + "\n\n" }

func stcStart(usage string) string {
	return stcEvent("message_start", `{"type":"message_start","message":{"role":"assistant","content":[],"usage":`+usage+`}}`)
}

func stcBlock(i int, start string, deltas ...string) string {
	out := stcEvent("content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":%s}`, i, start))
	for _, d := range deltas {
		out += stcEvent("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":%s}`, i, d))
	}
	return out + stcEvent("content_block_stop", fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, i))
}

func stcTextDelta(s string) string { return fmt.Sprintf(`{"type":"text_delta","text":%q}`, s) }

func stcJSONDelta(s string) string {
	return fmt.Sprintf(`{"type":"input_json_delta","partial_json":%q}`, s)
}

func stcEnd(stop, usage string) string {
	return stcEvent("message_delta", `{"type":"message_delta","delta":{"stop_reason":"`+stop+`"},"usage":`+usage+`}`) +
		stcEvent("message_stop", `{"type":"message_stop"}`)
}

// stcHello — законченный ответ с текстом s.
func stcHello(s string) string {
	return stcStart(`{"input_tokens":1,"output_tokens":0}`) +
		stcBlock(0, `{"type":"text","text":""}`, stcTextDelta(s)) +
		stcEnd("end_turn", `{"output_tokens":2}`)
}

func stcClient(delays int) *StreamClient {
	d := make([]time.Duration, delays)
	for i := range d {
		d[i] = time.Millisecond
	}
	return NewStreamClient(StreamOptions{RetryDelays: d})
}

func stcReq(url string) StreamRequest {
	return StreamRequest{BaseURL: url, Model: "m", MaxTokens: 100, System: "sys",
		Messages: []Message{{Role: "user", Content: json.RawMessage(`"hi"`)}}}
}

type stcLog struct{ events []StreamEvent }

func (l *stcLog) add(ev StreamEvent) { l.events = append(l.events, ev) }

// text склеивает куски вида kind после последнего повтора.
func (l *stcLog) text(kind StreamEventKind) string {
	out := ""
	for _, ev := range l.events {
		switch ev.Kind {
		case StreamRetry:
			out = ""
		case kind:
			out += ev.Text
		}
	}
	return out
}

func (l *stcLog) count(kind StreamEventKind) int {
	n := 0
	for _, ev := range l.events {
		if ev.Kind == kind {
			n++
		}
	}
	return n
}

func stcBlocks(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var out []map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("content не массив блоков: %v: %s", err, raw)
	}
	return out
}

func TestStreamRecordedReply(t *testing.T) {
	data, err := os.ReadFile("testdata/stream_tools.sse")
	if err != nil {
		t.Fatal(err)
	}
	_, url := stcNew(t, stcSSE(string(data)))
	var log stcLog
	rep, err := stcClient(0).Send(context.Background(), stcReq(url), log.add)
	if err != nil {
		t.Fatal(err)
	}
	if rep.StopReason != "tool_use" {
		t.Errorf("stop_reason = %q", rep.StopReason)
	}
	if want := (StreamUsage{InputTokens: 195, OutputTokens: 83}); rep.Usage != want {
		t.Errorf("usage = %+v, нужно %+v", rep.Usage, want)
	}
	blocks := stcBlocks(t, rep.Content)
	if len(blocks) != 4 {
		t.Fatalf("блоков %d, нужно 4: %s", len(blocks), rep.Content)
	}
	if blocks[0]["type"] != "thinking" || blocks[0]["thinking"] == "" || blocks[0]["thinking"] != log.text(StreamThinking) {
		t.Errorf("рассуждения блока и событий расходятся: %v / %q", blocks[0], log.text(StreamThinking))
	}
	if blocks[1]["type"] != "text" || blocks[1]["text"] == "" || blocks[1]["text"] != log.text(StreamText) {
		t.Errorf("текст блока и событий расходится: %v / %q", blocks[1], log.text(StreamText))
	}
	for i, path := range []string{"a.go", "b.go"} {
		b := blocks[2+i]
		in, _ := b["input"].(map[string]any)
		if b["type"] != "tool_use" || b["name"] != "read_file" || in["path"] != path || b["id"] == "" {
			t.Errorf("вызов %d = %v, нужен read_file %s", i, b, path)
		}
	}
	var starts []StreamEvent
	for _, ev := range log.events {
		if ev.Kind == StreamToolStart {
			starts = append(starts, ev)
		}
	}
	if len(starts) != 2 || starts[0].ToolName != "read_file" || starts[0].ToolID != blocks[2]["id"] || starts[0].Index != 2 || starts[1].Index != 3 {
		t.Errorf("начала вызовов = %+v", starts)
	}
}

func TestStreamPartVisibleBeforeEnd(t *testing.T) {
	seen := make(chan struct{})
	_, url := stcNew(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, stcStart(`{"input_tokens":1}`)+
			stcEvent("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)+
			stcEvent("content_block_delta", `{"type":"content_block_delta","index":0,"delta":`+stcTextDelta("first")+`}`))
		w.(http.Flusher).Flush()
		select {
		case <-seen:
		case <-time.After(5 * time.Second):
			return // поток обрывается: клиент копил ответ до конца
		}
		_, _ = io.WriteString(w, stcEvent("content_block_stop", `{"type":"content_block_stop","index":0}`)+stcEnd("end_turn", `{"output_tokens":1}`))
	})
	var once sync.Once
	rep, err := stcClient(0).Send(context.Background(), stcReq(url), func(ev StreamEvent) {
		if ev.Kind == StreamText && ev.Text == "first" {
			once.Do(func() { close(seen) })
		}
	})
	if err != nil {
		t.Fatalf("часть ответа не пришла до его конца: %v", err)
	}
	if rep.StopReason != "end_turn" {
		t.Errorf("stop_reason = %q", rep.StopReason)
	}
}

func TestStreamRequestShape(t *testing.T) {
	s, url := stcNew(t, stcSSE(stcHello("ok")))
	req := stcReq(url + "/")
	req.Tools = []tools.Spec{{Name: "grep", Description: "d", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	if _, err := stcClient(0).Send(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	b := s.bodies[0]
	if s.paths[0] != "/v1/messages" {
		t.Errorf("путь = %q", s.paths[0])
	}
	if b["stream"] != true || b["model"] != "m" || b["max_tokens"] != float64(100) || b["system"] != "sys" {
		t.Errorf("тело = %v", b)
	}
	if ts, _ := b["tools"].([]any); len(ts) != 1 {
		t.Errorf("tools = %v", b["tools"])
	}
	if h := s.headers[0]; h.Get("anthropic-version") != anthropicVersion || h.Get("x-api-key") != "local" || h.Get("content-type") != "application/json" {
		t.Errorf("заголовки = %v", h)
	}
}

func TestStreamUsageFromStartAndDelta(t *testing.T) {
	body := stcStart(`{"input_tokens":7,"cache_read_input_tokens":100,"cache_creation_input_tokens":5,"output_tokens":1}`) +
		stcBlock(0, `{"type":"text","text":""}`, stcTextDelta("x")) +
		stcEnd("end_turn", `{"input_tokens":8,"output_tokens":9}`)
	_, url := stcNew(t, stcSSE(body))
	rep, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := StreamUsage{InputTokens: 8, CacheReadInputTokens: 100, CacheCreationInputTokens: 5, OutputTokens: 9}
	if rep.Usage != want {
		t.Errorf("usage = %+v, нужно %+v", rep.Usage, want)
	}
}

func TestStreamCutIsRetried(t *testing.T) {
	cut := stcStart(`{"input_tokens":1}`) +
		stcEvent("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`) +
		stcEvent("content_block_delta", `{"type":"content_block_delta","index":0,"delta":`+stcTextDelta("lost")+`}`)
	s, url := stcNew(t, stcSSE(cut), stcSSE(stcHello("whole")))
	var log stcLog
	rep, err := stcClient(1).Send(context.Background(), stcReq(url), log.add)
	if err != nil {
		t.Fatal(err)
	}
	if s.count() != 2 || log.count(StreamRetry) != 1 {
		t.Errorf("запросов %d, событий повтора %d; нужно 2 и 1", s.count(), log.count(StreamRetry))
	}
	if b := stcBlocks(t, rep.Content); len(b) != 1 || b[0]["text"] != "whole" {
		t.Errorf("content = %s", rep.Content)
	}
	if got := log.text(StreamText); got != "whole" {
		t.Errorf("после повтора показано %q", got)
	}
	for _, ev := range log.events {
		if ev.Kind == StreamRetry && ev.Text == "" {
			t.Error("событие повтора без причины")
		}
	}
}

func TestStreamEndWithoutMessageStopIsCut(t *testing.T) {
	whole := stcHello("x")
	body := strings.Replace(whole, stcEvent("message_stop", `{"type":"message_stop"}`), "", 1)
	if body == whole {
		t.Fatal("фикстура не изменилась")
	}
	_, url := stcNew(t, stcSSE(body))
	if _, err := stcClient(0).Send(context.Background(), stcReq(url), nil); err == nil {
		t.Fatal("поток без message_stop принят за законченный ответ")
	}
}

func TestStreamStatusRetries(t *testing.T) {
	for _, code := range []int{500, 503, 429} {
		s, url := stcNew(t, stcStatus(code, "busy"), stcSSE(stcHello("ok")))
		if _, err := stcClient(1).Send(context.Background(), stcReq(url), nil); err != nil {
			t.Errorf("%d: %v", code, err)
		}
		if s.count() != 2 {
			t.Errorf("%d: запросов %d, нужно 2", code, s.count())
		}
	}
}

func TestStreamRetriesExhausted(t *testing.T) {
	s, url := stcNew(t, stcStatus(503, "still loading"))
	_, err := stcClient(2).Send(context.Background(), stcReq(url), nil)
	var me *ModelError
	if !errors.As(err, &me) || me.Status != 503 || !strings.Contains(err.Error(), "still loading") {
		t.Errorf("ошибка = %v", err)
	}
	if s.count() != 3 {
		t.Errorf("запросов %d, нужно 3", s.count())
	}
}

func TestStreamBadRequestNotRetried(t *testing.T) {
	s, url := stcNew(t, stcStatus(400, `{"error":{"type":"invalid_request_error","message":"request exceeds the context window: 5 > 4"}}`))
	_, err := stcClient(2).Send(context.Background(), stcReq(url), nil)
	var me *ModelError
	if !errors.As(err, &me) {
		t.Fatalf("ошибка = %v, нужна *ModelError", err)
	}
	if me.Status != 400 || me.Type != "invalid_request_error" || me.Message != "request exceeds the context window: 5 > 4" {
		t.Errorf("ошибка = %+v", me)
	}
	if s.count() != 1 {
		t.Errorf("запросов %d, нужен 1", s.count())
	}
}

func TestStreamErrorEvent(t *testing.T) {
	errEv := func(typ string) string {
		return stcStart(`{"input_tokens":1}`) + stcEvent("error", `{"type":"error","error":{"type":"`+typ+`","message":"boom"}}`)
	}
	for _, typ := range []string{"overloaded_error", "api_error"} {
		s, url := stcNew(t, stcSSE(errEv(typ)), stcSSE(stcHello("ok")))
		if _, err := stcClient(1).Send(context.Background(), stcReq(url), nil); err != nil || s.count() != 2 {
			t.Errorf("%s: err=%v, запросов %d", typ, err, s.count())
		}
	}
	s, url := stcNew(t, stcSSE(errEv("invalid_request_error")))
	_, err := stcClient(2).Send(context.Background(), stcReq(url), nil)
	var me *ModelError
	if !errors.As(err, &me) || me.Status != 0 || me.Type != "invalid_request_error" || me.Message != "boom" {
		t.Errorf("ошибка = %v", err)
	}
	if s.count() != 1 {
		t.Errorf("запросов %d, нужен 1", s.count())
	}
}

func TestStreamCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, url := stcNew(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, stcStart(`{"input_tokens":1}`)+
			stcEvent("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)+
			stcEvent("content_block_delta", `{"type":"content_block_delta","index":0,"delta":`+stcTextDelta("a")+`}`))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	var log stcLog
	began := time.Now()
	_, err := stcClient(2).Send(ctx, stcReq(url), func(ev StreamEvent) {
		log.add(ev)
		if ev.Kind == StreamText {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("ошибка = %v, нужна отмена", err)
	}
	if time.Since(began) > 3*time.Second {
		t.Error("отмена ждала сервер")
	}
	if s.count() != 1 || log.count(StreamRetry) != 0 {
		t.Errorf("после отмены был повтор: запросов %d", s.count())
	}
}

func TestStreamCancelDuringRetryPause(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, url := stcNew(t, stcStatus(500, "x"))
	c := NewStreamClient(StreamOptions{RetryDelays: []time.Duration{time.Minute}})
	began := time.Now()
	_, err := c.Send(ctx, stcReq(url), nil)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 3*time.Second {
		t.Errorf("ошибка = %v за %s", err, time.Since(began))
	}
}

func TestStreamToolInput(t *testing.T) {
	tool := `{"type":"tool_use","id":"t1","name":"glob","input":{}}`
	wrap := func(stop string, deltas ...string) string {
		return stcStart(`{"input_tokens":1}`) + stcBlock(0, `{"type":"text","text":""}`, stcTextDelta("go")) +
			stcBlock(1, tool, deltas...) + stcEnd(stop, `{"output_tokens":1}`)
	}
	t.Run("без кусков", func(t *testing.T) {
		_, url := stcNew(t, stcSSE(wrap("tool_use")))
		rep, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
		if err != nil {
			t.Fatal(err)
		}
		b := stcBlocks(t, rep.Content)
		if in, ok := b[1]["input"].(map[string]any); !ok || len(in) != 0 {
			t.Errorf("input = %v, нужен {}", b[1]["input"])
		}
	})
	t.Run("обрыв по max_tokens", func(t *testing.T) {
		s, url := stcNew(t, stcSSE(wrap("max_tokens", stcJSONDelta(`{"pattern":"*.`))))
		rep, err := stcClient(2).Send(context.Background(), stcReq(url), nil)
		if err != nil {
			t.Fatal(err)
		}
		if b := stcBlocks(t, rep.Content); len(b) != 1 || b[0]["type"] != "text" || rep.StopReason != "max_tokens" {
			t.Errorf("content = %s, stop = %s", rep.Content, rep.StopReason)
		}
		if s.count() != 1 {
			t.Errorf("запросов %d, нужен 1", s.count())
		}
	})
	t.Run("обрыв по max_tokens до входа", func(t *testing.T) {
		_, url := stcNew(t, stcSSE(wrap("max_tokens")))
		rep, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
		if err != nil {
			t.Fatal(err)
		}
		if b := stcBlocks(t, rep.Content); len(b) != 1 || b[0]["type"] != "text" {
			t.Errorf("незаконченный вызов попал в ответ: %s", rep.Content)
		}
	})
	t.Run("неразбираемый вход", func(t *testing.T) {
		s, url := stcNew(t, stcSSE(wrap("tool_use", stcJSONDelta(`{"pattern":`))), stcSSE(wrap("tool_use", stcJSONDelta(`{"pattern"`), stcJSONDelta(`:"a"}`))))
		rep, err := stcClient(1).Send(context.Background(), stcReq(url), nil)
		if err != nil {
			t.Fatal(err)
		}
		in, _ := stcBlocks(t, rep.Content)[1]["input"].(map[string]any)
		if in["pattern"] != "a" || s.count() != 2 {
			t.Errorf("input = %v, запросов %d", in, s.count())
		}
	})
}

func TestStreamLongLine(t *testing.T) {
	big := strings.Repeat("я", 2<<20)
	raw, _ := json.Marshal(map[string]string{"content": big})
	body := stcStart(`{"input_tokens":1}`) +
		stcBlock(0, `{"type":"tool_use","id":"t","name":"write_file","input":{}}`, stcJSONDelta(string(raw))) +
		stcEnd("tool_use", `{"output_tokens":1}`)
	_, url := stcNew(t, stcSSE(body))
	rep, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	in, _ := stcBlocks(t, rep.Content)[0]["input"].(map[string]any)
	if in["content"] != big {
		t.Error("длинный вход инструмента искажён")
	}
}

func TestStreamUnknownAndFraming(t *testing.T) {
	body := ": keep-alive\n\n" + stcEvent("ping", `{"type":"ping"}`) + stcStart(`{"input_tokens":1}`) +
		stcBlock(0, `{"type":"thinking","thinking":"","signature":""}`,
			`{"type":"thinking_delta","thinking":"hm"}`, `{"type":"signature_delta","signature":"sig"}`, `{"type":"new_delta","x":1}`) +
		stcEvent("new_event", `{"type":"new_event"}`) +
		stcBlock(1, `{"type":"text","text":""}`, stcTextDelta("ok")) +
		stcEnd("end_turn", `{"output_tokens":1}`)
	for name, b := range map[string]string{"LF": body, "CRLF": strings.ReplaceAll(body, "\n", "\r\n"), "без пробела": strings.ReplaceAll(body, "data: ", "data:")} {
		_, url := stcNew(t, stcSSE(b))
		rep, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		bl := stcBlocks(t, rep.Content)
		if len(bl) != 2 || bl[0]["thinking"] != "hm" || bl[0]["signature"] != "sig" || bl[1]["text"] != "ok" {
			t.Errorf("%s: content = %s", name, rep.Content)
		}
	}
}

func TestStreamResponseModel(t *testing.T) {
	for _, tc := range []struct {
		read       readFunc
		data, want string
	}{
		{readStream, `data: {"type":"message_start","message":{"model":"served"}}
data: {"type":"message_stop"}
`, "served"},
		{readOpenAIStream, `data: {"model":"served","choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}
data: [DONE]
`, "served"},
		{readOpenAIStream, `data: {"model":"other","choices":[]}
data: {"model":"served","choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}
data: [DONE]
`, ""},
	} {
		got, _, err := tc.read(strings.NewReader(tc.data), func(StreamEvent) {})
		if err != nil || got.Model != tc.want {
			t.Fatal(got, err)
		}
	}
}
