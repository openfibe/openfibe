package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/secrets"
)

// Сценарии chat-sessions «Модель по API» и «Ключ модели по API» (chat-any-model).
// Хелперы — с префиксом api.

// apiServer — поддельный сервис в формате openai: n-й запрос получает n-й поток.
type apiServer struct {
	mu      sync.Mutex
	bodies  []map[string]any
	headers []http.Header
	gets    int
	replies []string // тела потоков; "401" — отказ с ключом
	url     string
}

func apiNew(t *testing.T, replies ...string) *apiServer {
	t.Helper()
	s := &apiServer{replies: replies}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *apiServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if r.Method == http.MethodGet {
		s.gets++
		s.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	n := len(s.bodies)
	s.bodies = append(s.bodies, body)
	s.headers = append(s.headers, r.Header.Clone())
	reply := `data: {"choices":[{"delta":{"content":"no more replies"},"finish_reason":"stop"}]}` + "\n\n"
	if n < len(s.replies) {
		reply = s.replies[n]
	}
	s.mu.Unlock()
	if reply == "401" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error"}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, reply)
}

func (s *apiServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

func apiChunk(delta, finish string) string {
	fr := "null"
	if finish != "" {
		fr = fmt.Sprintf("%q", finish)
	}
	return fmt.Sprintf("data: {\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", delta, fr)
}

func apiText(text string) string {
	v, _ := json.Marshal(text)
	return apiChunk(`{"content":`+string(v)+`}`, "stop") + "data: [DONE]\n\n"
}

// apiEnv — диалог, где профиль gpt — модель по API на сервере srv.
func apiEnv(t *testing.T, srv *apiServer, lane config.Lane, keys secrets.Store) *chtEnv {
	t.Helper()
	st := chtNewStand(t, chtSteps(chtText("local reply")))
	e := chtNew(t, st, func(o *chat.Options) { o.Keys = keys })
	e.load = func(string) (*config.Config, error) {
		return &config.Config{DefaultLocal: "local", Profiles: map[string]config.Profile{
			"local": {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen-test", Lane: config.LaneFree},
			"gpt":   {Kind: config.KindAPI, Format: config.FormatOpenAI, BaseURL: srv.url + "/v1", Model: "gpt-test", Lane: lane},
		}}, nil
	}
	e.restart()
	return e
}

func apiKeys(t *testing.T, origin, key string) secrets.File {
	t.Helper()
	f := secrets.File{Path: filepath.Join(t.TempDir(), "api-keys.yaml")}
	if err := f.Set(context.Background(), origin, key); err != nil {
		t.Fatal(err)
	}
	return f
}

func apiOrigin(t *testing.T, url string) string {
	t.Helper()
	o, err := config.Origin(url)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// «Диалог с моделью в формате OpenAI» и «Поток ответа в формате OpenAI».
func TestAPIModelOpenAIDialogue(t *testing.T) {
	t.Parallel()
	call := apiChunk(`{"role":"assistant","reasoning_content":"look at a.go"}`, "") +
		apiChunk(`{"content":"Reading."}`, "") +
		apiChunk(`{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"pa"}}]}`, "") +
		apiChunk(`{"tool_calls":[{"index":0,"function":{"arguments":"th\":\"a."}}]}`, "") +
		apiChunk(`{"tool_calls":[{"index":0,"function":{"arguments":"go\"}"}}]}`, "") +
		apiChunk(`{}`, "tool_calls") +
		`data: {"choices":[],"usage":{"prompt_tokens":10000,"completion_tokens":500,"prompt_tokens_details":{"cached_tokens":8000}}}` + "\n\n" +
		"data: [DONE]\n\n"
	srv := apiNew(t, call, apiText("done"))
	e := apiEnv(t, srv, config.LanePaid, apiKeys(t, apiOrigin(t, srv.url), "sk-test-key"))
	e.write("a.go", "package a\n")
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "gpt"))
	e.send(id, "read a.go")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("turn %s: %s\n%s", turn.State, turn.Reason, e.transcript(id))
	}
	if srv.count() != 2 {
		t.Fatalf("requests: %d", srv.count())
	}
	for _, h := range srv.headers {
		if h.Get("Authorization") != "Bearer sk-test-key" {
			t.Errorf("auth %q", h.Get("Authorization"))
		}
	}
	raw, _ := json.Marshal(srv.bodies[1]["messages"])
	msgs := string(raw)
	for _, want := range []string{`"role":"system"`, `"tool_calls":[{"function":{"arguments":"{\"path\":\"a.go\"}","name":"read_file"},"id":"call_1","type":"function"}]`,
		`"role":"tool"`, `"tool_call_id":"call_1"`, "package a"} {
		if !strings.Contains(msgs, want) {
			t.Errorf("second request lacks %s: %s", want, msgs)
		}
	}
	if strings.Contains(msgs, "look at a.go") {
		t.Errorf("reasoning sent back: %s", msgs)
	}
	st := e.open(id)
	var first history.Message
	for _, m := range st.Messages {
		if m.Role == "assistant" {
			first = m
			break
		}
	}
	var blocks []map[string]any
	if err := json.Unmarshal(first.Content, &blocks); err != nil || len(blocks) != 3 {
		t.Fatalf("assistant blocks %s", first.Content)
	}
	if blocks[0]["type"] != "thinking" || blocks[1]["type"] != "text" || blocks[2]["type"] != "tool_use" {
		t.Errorf("block types %s", first.Content)
	}
	if first.InputTokens != 2000 || first.CachedTokens != 8000 || first.OutputTokens != 500 {
		t.Errorf("tokens in %d cached %d out %d", first.InputTokens, first.CachedTokens, first.OutputTokens)
	}
	tr := e.transcript(id)
	if !strings.Contains(tr, "tool_result") || strings.Contains(tr, "sk-test-key") {
		t.Errorf("transcript:\n%s", tr)
	}
	if st.Usage.PaidTurns != 1 {
		t.Errorf("paid turns %d", st.Usage.PaidTurns)
	}
	// Окно не задано профилем: сервис о нём не спрашивают.
	if srv.gets != 0 {
		t.Errorf("GET requests to the service: %d", srv.gets)
	}
}

// «Смена формата посреди диалога»: локальная модель получает прежние вызовы блоками Anthropic.
func TestAPIModelSwitchToLocal(t *testing.T) {
	t.Parallel()
	call := apiChunk(`{"reasoning_content":"hmm"}`, "") +
		apiChunk(`{"tool_calls":[{"index":0,"id":"call_7","function":{"name":"read_file","arguments":"{\"path\":\"a.go\"}"}}]}`, "tool_calls") + "data: [DONE]\n\n"
	srv := apiNew(t, call, apiText("read it"))
	e := apiEnv(t, srv, config.LaneFree, nil)
	e.write("a.go", "package a\n")
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "gpt"))
	e.send(id, "read a.go")
	e.ended(id, 1)
	e.must(e.svc.SetModel(context.Background(), id, "local"))
	e.send(id, "continue")
	if turn := e.ended(id, 2); turn.State != history.TurnDone {
		t.Fatalf("turn 2: %s %s", turn.State, turn.Reason)
	}
	reqs := e.stand.all()
	if len(reqs) != 1 {
		t.Fatalf("stand requests %d", len(reqs))
	}
	var all strings.Builder
	for _, m := range reqs[0].Messages {
		for _, b := range m.Content {
			all.Write(b)
		}
	}
	got := all.String()
	if !strings.Contains(got, `"tool_use"`) || !strings.Contains(got, `"call_7"`) || !strings.Contains(got, `"tool_result"`) {
		t.Errorf("local request lacks the tool history: %s", got)
	}
	if strings.Contains(got, "hmm") {
		t.Errorf("other model's reasoning sent: %s", got)
	}
}

// «Рассуждения без подписи»: тот же профиль после смены формата на anthropic.
func TestAPIModelUnsignedThinkingDropped(t *testing.T) {
	t.Parallel()
	srv := apiNew(t, apiChunk(`{"reasoning_content":"secret thoughts"}`, "")+apiText("first"))
	st := chtNewStand(t, chtSteps(chtText("second")))
	e := chtNew(t, st, nil)
	format := config.FormatOpenAI
	e.load = func(string) (*config.Config, error) {
		p := config.Profile{Kind: config.KindAPI, Format: format, BaseURL: srv.url + "/v1", Model: "m", Lane: config.LaneFree}
		if format == config.FormatAnthropic {
			p.BaseURL = st.url
		}
		return &config.Config{Profiles: map[string]config.Profile{"api": p}}, nil
	}
	e.restart()
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "api"))
	e.send(id, "one")
	e.ended(id, 1)
	format = config.FormatAnthropic
	e.send(id, "two")
	if turn := e.ended(id, 2); turn.State != history.TurnDone {
		t.Fatalf("turn 2: %s %s", turn.State, turn.Reason)
	}
	reqs := st.all()
	if len(reqs) != 1 {
		t.Fatalf("requests %d", len(reqs))
	}
	for _, m := range reqs[0].Messages {
		for _, b := range m.Content {
			if strings.Contains(string(b), "secret thoughts") {
				t.Errorf("unsigned thinking sent: %s", b)
			}
		}
	}
}

// «Ключ только своему адресу»: ключ другого сервиса не уходит своему серверу.
func TestAPIModelKeyOnlyForItsOrigin(t *testing.T) {
	t.Parallel()
	srv := apiNew(t, apiText("hi"))
	e := apiEnv(t, srv, config.LaneFree, apiKeys(t, "https://api.z.ai", "sk-zai"))
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "gpt"))
	e.send(id, "hello")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("turn %s: %s", turn.State, turn.Reason)
	}
	if h := srv.headers[0]; h.Get("Authorization") != "" || h.Get("x-api-key") != "" {
		t.Errorf("headers %v", h)
	}
}

// «Ключа нет» и «Свой сервер без ключа».
func TestAPIModelNoKey(t *testing.T) {
	t.Parallel()
	srv := apiNew(t, apiText("hi"))
	e := apiEnv(t, srv, config.LanePaid, nil)
	origin := apiOrigin(t, srv.url)
	models, err := e.svc.Models(context.Background(), e.root)
	if err != nil {
		t.Fatal(err)
	}
	want := "no API key is saved for " + origin
	found := false
	for _, m := range models {
		if m.Name == "gpt" {
			found = true
			if !m.Paid || !strings.Contains(m.Unavailable, want) {
				t.Errorf("gpt: %+v", m)
			}
		}
	}
	if !found {
		t.Fatal("gpt not listed")
	}
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "gpt"))
	if err := e.svc.Send(context.Background(), id, "hello"); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("send: %v", err)
	}
	if srv.count() != 0 {
		t.Errorf("requests sent: %d", srv.count())
	}

	free := apiEnv(t, srv, config.LaneFree, nil)
	id = free.create()
	free.must(free.svc.SetModel(context.Background(), id, "gpt"))
	free.send(id, "hello")
	if turn := free.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("free turn %s: %s", turn.State, turn.Reason)
	}
}

type apiBrokenStore struct{}

func (apiBrokenStore) Get(context.Context, string) (string, bool, error) {
	return "", false, errors.New("read API key for x: security exited with code 51")
}
func (apiBrokenStore) Set(context.Context, string, string) error { return nil }
func (apiBrokenStore) Delete(context.Context, string) error      { return nil }

// Сбой хранилища — причина сбоя, а не «ключа нет».
func TestAPIModelKeyStoreFailure(t *testing.T) {
	t.Parallel()
	srv := apiNew(t, apiText("hi"))
	e := apiEnv(t, srv, config.LaneFree, apiBrokenStore{})
	models, err := e.svc.Models(context.Background(), e.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range models {
		if m.Name == "gpt" && !strings.Contains(m.Unavailable, "code 51") {
			t.Errorf("gpt: %+v", m)
		}
	}
}

// «Ключ не в тексте ошибки».
func TestAPIModelRejectedKey(t *testing.T) {
	t.Parallel()
	srv := apiNew(t, "401")
	e := apiEnv(t, srv, config.LanePaid, apiKeys(t, apiOrigin(t, srv.url), "sk-leak-check"))
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "gpt"))
	e.send(id, "hello")
	turn := e.ended(id, 1)
	if turn.State != history.TurnFailed || !strings.Contains(turn.Reason, "Incorrect API key") || strings.Contains(turn.Reason, "sk-leak-check") {
		t.Fatalf("turn %s: %s", turn.State, turn.Reason)
	}
	if strings.Contains(e.transcript(id), "sk-leak-check") {
		t.Error("key in the dialogue")
	}
}

// Ручное сжатие профилем API: сводку пишет тот же сервис с ключом и в своём формате.
func TestAPIModelCompaction(t *testing.T) {
	t.Parallel()
	srv := apiNew(t)
	e := apiEnv(t, srv, config.LanePaid, apiKeys(t, apiOrigin(t, srv.url), "sk-c"))
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "gpt"))
	for i := 1; i <= 5; i++ {
		e.send(id, fmt.Sprintf("question %d", i))
		e.ended(id, i)
	}
	e.must(e.svc.Compact(context.Background(), id))
	srv.mu.Lock()
	defer srv.mu.Unlock()
	found := false
	for i, b := range srv.bodies {
		if _, tools := b["tools"]; tools {
			continue
		}
		found = true
		if srv.headers[i].Get("Authorization") != "Bearer sk-c" {
			t.Errorf("summary auth %q", srv.headers[i].Get("Authorization"))
		}
		if _, ok := b["max_completion_tokens"]; !ok {
			t.Errorf("summary body %v", b)
		}
	}
	if !found {
		t.Fatal("no summary request")
	}
}

// Рассуждения без подписи от сервиса с API Anthropic (так отвечает стенд) уходят ему
// обратно в цикле инструментов: убираются только рассуждения формата openai.
func TestAPIModelAnthropicThinkingKept(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtReply{blocks: []string{`{"type":"thinking","thinking":"check the file"}`, chtCall("c1", "read_file", `{"path":"a.go"}`)}, stop: "tool_use"},
		chtText("done"),
	))
	e := chtNew(t, st, nil)
	e.load = func(string) (*config.Config, error) {
		return &config.Config{Profiles: map[string]config.Profile{
			"api": {Kind: config.KindAPI, Format: config.FormatAnthropic, BaseURL: st.url, Model: "m", Lane: config.LaneFree}}}, nil
	}
	e.restart()
	e.write("a.go", "package a\n")
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "api"))
	e.send(id, "read a.go")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("turn %s: %s", turn.State, turn.Reason)
	}
	reqs := st.all()
	if len(reqs) != 2 {
		t.Fatalf("requests %d", len(reqs))
	}
	var body strings.Builder
	for _, m := range reqs[1].Messages {
		for _, b := range m.Content {
			body.Write(b)
		}
	}
	if !strings.Contains(body.String(), "check the file") {
		t.Errorf("thinking dropped: %s", body.String())
	}
}
