package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// Тесты chat-any-model: ключ API и формат openai. Хелперы — с префиксом oai.

func oaiChunk(delta string, finish string) string {
	fr := "null"
	if finish != "" {
		fr = fmt.Sprintf("%q", finish)
	}
	return fmt.Sprintf("data: {\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", delta, fr)
}

func oaiUsage(prompt, cached, completion int) string {
	return fmt.Sprintf("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":%d,\"completion_tokens\":%d,\"prompt_tokens_details\":{\"cached_tokens\":%d}}}\n\n", prompt, completion, cached)
}

const oaiDone = "data: [DONE]\n\n"

func oaiReq(url string) StreamRequest {
	r := stcReq(url)
	r.Format = "openai"
	return r
}

func TestAnthropicKeyHeaders(t *testing.T) {
	s, url := stcNew(t, stcSSE(stcHello("ok")))
	c := stcClient(0)
	req := stcReq(url)
	if _, err := c.Send(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	req.APIKey = "sk-1"
	if _, err := c.Send(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	if h := s.headers[0]; h.Get("x-api-key") != "local" || h.Get("Authorization") != "" {
		t.Errorf("без ключа: %v", h)
	}
	if h := s.headers[1]; h.Get("x-api-key") != "sk-1" || h.Get("Authorization") != "Bearer sk-1" || h.Get("anthropic-version") == "" {
		t.Errorf("с ключом: %v", h)
	}
	if s.paths[1] != "/v1/messages" {
		t.Errorf("path %s", s.paths[1])
	}
}

func TestAnthropicOfficialOnlyXAPIKey(t *testing.T) {
	h := http.Header{}
	setAPIHeaders(h, "https://api.anthropic.com", "anthropic", "sk-ant")
	if h.Get("x-api-key") != "sk-ant" || h.Get("Authorization") != "" {
		t.Fatalf("headers %v", h)
	}
}

// История диалога в блоках Anthropic переводится в Chat Completions.
func TestOpenAIRequestShape(t *testing.T) {
	s, url := stcNew(t, stcSSE(oaiChunk(`{"role":"assistant","content":"done"}`, "stop")+oaiDone))
	req := oaiReq(url)
	req.APIKey = "sk-o"
	req.Tools = []tools.Spec{{Name: "read_file", Description: "read", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	req.Messages = []Message{
		{Role: "user", Content: json.RawMessage(`"read a.go"`)},
		{Role: "assistant", Content: json.RawMessage(`[{"type":"thinking","thinking":"hmm","signature":"s"},{"type":"text","text":"Reading."},{"type":"tool_use","id":"call_1","name":"read_file","input":{"path":"a.go"}}]`)},
		{Role: "user", Content: json.RawMessage(`[{"type":"tool_result","tool_use_id":"call_1","content":[{"type":"text","text":"package a"}]},{"type":"text","text":"and?"}]`)},
	}
	if _, err := stcClient(0).Send(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	if s.paths[0] != "/chat/completions" {
		t.Errorf("path %s", s.paths[0])
	}
	if h := s.headers[0]; h.Get("Authorization") != "Bearer sk-o" || h.Get("x-api-key") != "" {
		t.Errorf("headers %v", h)
	}
	b := s.bodies[0]
	if b["model"] != "m" || b["stream"] != true || b["max_completion_tokens"] != float64(100) {
		t.Errorf("body %v", b)
	}
	if so, _ := b["stream_options"].(map[string]any); so["include_usage"] != true {
		t.Errorf("stream_options %v", b["stream_options"])
	}
	raw, _ := json.Marshal(b["messages"])
	var msgs []map[string]any
	_ = json.Unmarshal(raw, &msgs)
	want := []map[string]any{
		{"role": "system", "content": "sys"},
		{"role": "user", "content": "read a.go"},
		{"role": "assistant", "content": "Reading.", "tool_calls": []any{map[string]any{"id": "call_1", "type": "function",
			"function": map[string]any{"name": "read_file", "arguments": `{"path":"a.go"}`}}}},
		{"role": "tool", "tool_call_id": "call_1", "content": "package a"},
		{"role": "user", "content": "and?"},
	}
	if !reflect.DeepEqual(msgs, want) {
		t.Errorf("messages:\n got %v\nwant %v", msgs, want)
	}
	raw, _ = json.Marshal(b["tools"])
	if string(raw) != `[{"function":{"description":"read","name":"read_file","parameters":{"type":"object"}},"type":"function"}]` {
		t.Errorf("tools %s", raw)
	}
}

// Поток: рассуждения, текст, вызов кусками, usage с кэшем.
func TestOpenAIStream(t *testing.T) {
	body := oaiChunk(`{"role":"assistant","reasoning_content":"think "}`, "") +
		oaiChunk(`{"reasoning":"more"}`, "") +
		oaiChunk(`{"content":"Hel"}`, "") +
		oaiChunk(`{"content":"lo"}`, "") +
		oaiChunk(`{"tool_calls":[{"index":0,"id":"call_9","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}]}`, "") +
		oaiChunk(`{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"a"}}]}`, "") +
		oaiChunk(`{"tool_calls":[{"index":0,"function":{"arguments":".go\"}"}}]}`, "") +
		oaiChunk(`{"tool_calls":[{"index":1,"function":{"name":"list_dir","arguments":""}}]}`, "") +
		oaiChunk(`{}`, "tool_calls") +
		oaiUsage(10000, 8000, 500) + oaiDone
	_, url := stcNew(t, stcSSE(body))
	var log stcLog
	reply, err := stcClient(0).Send(context.Background(), oaiReq(url), log.add)
	if err != nil {
		t.Fatal(err)
	}
	if log.text(StreamText) != "Hello" || log.text(StreamThinking) != "think more" || log.count(StreamToolStart) != 2 {
		t.Errorf("events %+v", log.events)
	}
	if reply.StopReason != "tool_use" {
		t.Errorf("stop %q", reply.StopReason)
	}
	if reply.Usage != (StreamUsage{InputTokens: 2000, CacheReadInputTokens: 8000, OutputTokens: 500}) {
		t.Errorf("usage %+v", reply.Usage)
	}
	blocks := stcBlocks(t, reply.Content)
	if len(blocks) != 4 {
		t.Fatalf("blocks %v", blocks)
	}
	if blocks[0]["type"] != "thinking" || blocks[0]["thinking"] != "think more" || blocks[0]["signature"] != "" || blocks[0]["format"] != "openai" {
		t.Errorf("thinking %v", blocks[0])
	}
	if blocks[1]["type"] != "text" || blocks[1]["text"] != "Hello" {
		t.Errorf("text %v", blocks[1])
	}
	in, _ := blocks[2]["input"].(map[string]any)
	if blocks[2]["type"] != "tool_use" || blocks[2]["id"] != "call_9" || blocks[2]["name"] != "read_file" || in["path"] != "a.go" {
		t.Errorf("tool %v", blocks[2])
	}
	if blocks[3]["name"] != "list_dir" || blocks[3]["id"] == "" || !reflect.DeepEqual(blocks[3]["input"], map[string]any{}) {
		t.Errorf("second tool %v", blocks[3])
	}
}

func TestOpenAIStopMapping(t *testing.T) {
	cases := map[string]string{"stop": "end_turn", "length": "max_tokens", "content_filter": "content_filter"}
	for finish, want := range cases {
		_, url := stcNew(t, stcSSE(oaiChunk(`{"content":"x"}`, "")+oaiChunk(`{}`, finish)+oaiDone))
		reply, err := stcClient(0).Send(context.Background(), oaiReq(url), nil)
		if err != nil || reply.StopReason != want {
			t.Errorf("%s: stop %q err %v", finish, reply.StopReason, err)
		}
	}
	// Вызовы с finish_reason stop — всё равно tool_use.
	_, url := stcNew(t, stcSSE(oaiChunk(`{"tool_calls":[{"index":0,"id":"c","function":{"name":"list_dir","arguments":"{}"}}]}`, "")+oaiChunk(`{}`, "stop")+oaiDone))
	reply, err := stcClient(0).Send(context.Background(), oaiReq(url), nil)
	if err != nil || reply.StopReason != "tool_use" {
		t.Errorf("stop with calls: %q %v", reply.StopReason, err)
	}
}

// Конец потока после finish_reason без [DONE] — законченный ответ; до него — обрыв.
func TestOpenAIStreamEnd(t *testing.T) {
	_, url := stcNew(t, stcSSE(oaiChunk(`{"content":"x"}`, "stop")))
	if _, err := stcClient(0).Send(context.Background(), oaiReq(url), nil); err != nil {
		t.Errorf("EOF after finish: %v", err)
	}
	s, url := stcNew(t, stcSSE(oaiChunk(`{"content":"x"}`, "")), stcSSE(oaiChunk(`{"content":"y"}`, "stop")+oaiDone))
	var log stcLog
	reply, err := stcClient(1).Send(context.Background(), oaiReq(url), log.add)
	if err != nil || s.count() != 2 || log.count(StreamRetry) != 1 {
		t.Fatalf("cut: err %v count %d", err, s.count())
	}
	if b := stcBlocks(t, reply.Content); b[0]["text"] != "y" {
		t.Errorf("reply %v", b)
	}
}

func TestOpenAIErrors(t *testing.T) {
	_, url := stcNew(t, stcSSE(`data: {"error":{"message":"overloaded","type":"server_error"}}`+"\n\n"))
	_, err := stcClient(0).Send(context.Background(), oaiReq(url), nil)
	var me *ModelError
	if !errors.As(err, &me) || me.Message != "overloaded" {
		t.Errorf("stream error %v", err)
	}
	_, url = stcNew(t, stcStatus(400, `[{"error":{"code":400,"message":"input token count exceeds the maximum","status":"INVALID_ARGUMENT"}}]`))
	_, err = stcClient(0).Send(context.Background(), oaiReq(url), nil)
	if !errors.As(err, &me) || me.Status != 400 || me.Message != "input token count exceeds the maximum" {
		t.Errorf("gemini error %v", err)
	}
	_, url = stcNew(t, stcStatus(401, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`))
	req := oaiReq(url)
	req.APIKey = "sk-very-secret"
	_, err = stcClient(0).Send(context.Background(), req, nil)
	if err == nil || strings.Contains(err.Error(), "sk-very-secret") || !strings.Contains(err.Error(), "Incorrect API key") {
		t.Errorf("401 %v", err)
	}
}

func TestListModels(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+" "+r.Header.Get("Authorization")+" "+r.Header.Get("x-api-key"))
		_, _ = w.Write([]byte(`{"data":[{"id":"m1"},{"id":"m2"}]}`))
	}))
	defer srv.Close()
	ms, err := ListModels(context.Background(), nil, srv.URL+"/api/v1", "openai", "sk-x")
	if err != nil || len(ms) != 2 || ms[0].ID != "m1" || ms[1].ID != "m2" {
		t.Fatalf("openai: %v %v", ms, err)
	}
	if _, err := ListModels(context.Background(), nil, srv.URL+"/anthropic", "anthropic", "sk-y"); err != nil {
		t.Fatal(err)
	}
	want := []string{"/api/v1/models Bearer sk-x ", "/anthropic/v1/models Bearer sk-y sk-y"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("requests %q", got)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }))
	defer bad.Close()
	_, err = ListModels(context.Background(), nil, bad.URL, "openai", "sk-secret-z")
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "sk-secret-z") {
		t.Errorf("401: %v", err)
	}
}

// Перенаправление на другой адрес: Go снимает Authorization, а x-api-key
// пересылает, поэтому запрос с ключом туда не идёт вовсе.
func TestKeyNotSentOnRedirect(t *testing.T) {
	var leaked []string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = append(leaked, r.URL.Path+" "+r.Header.Get("x-api-key")+" "+r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer other.Close()
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/same/v1/models" {
			http.Redirect(w, r, "/v1/models", http.StatusTemporaryRedirect)
			return
		}
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[{"id":"m"}]}`))
			return
		}
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer svc.Close()

	req := stcReq(svc.URL)
	req.APIKey = "sk-redirect"
	if _, err := stcClient(0).Send(context.Background(), req, nil); err == nil || strings.Contains(err.Error(), "sk-redirect") {
		t.Errorf("send: %v", err)
	}
	if _, err := ListModels(context.Background(), nil, svc.URL+"/x", "openai", "sk-redirect"); err == nil {
		t.Error("list models: no error")
	}
	if len(leaked) != 0 {
		t.Errorf("запрос ушёл на другой адрес: %q", leaked)
	}
	// Перенаправление в пределах того же адреса работает.
	if ms, err := ListModels(context.Background(), nil, svc.URL+"/same", "anthropic", "sk-redirect"); err != nil || len(ms) != 1 {
		t.Errorf("same origin: %v %v", ms, err)
	}
}

// Отказ перенаправления не повторяется.
func TestForeignRedirectNotRetried(t *testing.T) {
	var hits int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer other.Close()
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer svc.Close()
	req := stcReq(svc.URL)
	req.APIKey = "sk-r"
	_, err := stcClient(3).Send(context.Background(), req, nil)
	if err == nil || !strings.Contains(err.Error(), "redirect") || hits != 1 {
		t.Errorf("hits %d, err %v", hits, err)
	}
}

// chat-images: картинка пользователя — часть image_url; картинки результатов
// инструментов — одним сообщением user после всех сообщений tool.
func TestOpenAIImages(t *testing.T) {
	img := `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QUJD"}}`
	msgs, err := toOpenAI("", []Message{
		{Role: "user", Content: json.RawMessage(`[{"type":"text","text":"look"},` + img + `]`)},
		{Role: "assistant", Content: json.RawMessage(`[{"type":"tool_use","id":"c1","name":"read_file","input":{}},{"type":"tool_use","id":"c2","name":"read_file","input":{}}]`)},
		{Role: "user", Content: json.RawMessage(`[{"type":"tool_result","tool_use_id":"c1","content":[{"type":"text","text":"a.png: image/png"},` + img + `]},` +
			`{"type":"tool_result","tool_use_id":"c2","content":"plain"},{"type":"text","text":"next"}]`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(msgs)
	var got []map[string]any
	_ = json.Unmarshal(raw, &got)
	part := map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,QUJD"}}
	want := []map[string]any{
		{"role": "user", "content": []any{map[string]any{"type": "text", "text": "look"}, part}},
		{"role": "assistant", "tool_calls": []any{
			map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "read_file", "arguments": "{}"}},
			map[string]any{"id": "c2", "type": "function", "function": map[string]any{"name": "read_file", "arguments": "{}"}}}},
		{"role": "tool", "tool_call_id": "c1", "content": "a.png: image/png"},
		{"role": "tool", "tool_call_id": "c2", "content": "plain"},
		{"role": "user", "content": []any{map[string]any{"type": "text", "text": "Images from tool results:"}, part}},
		{"role": "user", "content": "next"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("messages:\n got %v\nwant %v", got, want)
	}
}
