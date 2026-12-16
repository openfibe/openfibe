package mcpserve

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var echo = Tool{Name: "echo", Description: "echo the input", InputSchema: json.RawMessage(`{"type":"object"}`)}

// post шлёт одно сообщение JSON-RPC с токеном token ("" — без заголовка).
func post(t *testing.T, s *Server, token string, body string, hdr ...string) (*http.Response, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, s.URL, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if len(bytes.TrimSpace(raw)) > 0 && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("response is not JSON: %q", raw)
		}
	}
	return resp, out
}

func start(t *testing.T, h Handler) *Server {
	t.Helper()
	s, err := Start([]Tool{echo}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestListensOnLoopbackOnly(t *testing.T) {
	s := start(t, nil)
	u, err := url.Parse(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	if host, _, _ := net.SplitHostPort(u.Host); host != "127.0.0.1" {
		t.Fatalf("server listens on %q, want 127.0.0.1", u.Host)
	}
	if u.Path != "/mcp" {
		t.Fatalf("path %q, want /mcp", u.Path)
	}
	if len(s.Token) < 32 {
		t.Fatalf("token %q is too short", s.Token)
	}
	other := start(t, nil)
	if other.Token == s.Token || other.URL == s.URL {
		t.Fatal("two servers share a token or an address")
	}
}

// Сценарий 6.2: чужой токен — отказ, инструмент не вызывается.
func TestForeignTokenRefused(t *testing.T) {
	var called atomic.Int32
	s := start(t, func(ctx context.Context, c Call) Result {
		called.Add(1)
		return Result{Content: "ran"}
	})
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{}}}`
	for _, tok := range []string{"", "wrong", s.Token + "x", strings.ToUpper(s.Token)} {
		resp, _ := post(t, s, tok, call)
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("token %q: status %d, want 401", tok, resp.StatusCode)
		}
	}
	// Страница в браузере токена не знает, но и с ним запрос со стороны отклоняется.
	resp, _ := post(t, s, s.Token, call, "Origin", "https://evil.example")
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("request with an Origin: status %d, want 403", resp.StatusCode)
	}
	if called.Load() != 0 {
		t.Fatalf("tool ran %d times without a valid token", called.Load())
	}
}

func TestHandshakeAndToolList(t *testing.T) {
	s := start(t, nil)
	resp, out := post(t, s, s.Token, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{}}}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("initialize: status %d", resp.StatusCode)
	}
	res := out["result"].(map[string]any)
	if res["protocolVersion"] != "2025-11-25" {
		t.Fatalf("protocol version %v, want the client's", res["protocolVersion"])
	}
	if _, ok := res["capabilities"].(map[string]any)["tools"]; !ok {
		t.Fatalf("no tools capability: %v", res)
	}
	if res["serverInfo"].(map[string]any)["name"] != "fibe" {
		t.Fatalf("server name: %v", res["serverInfo"])
	}

	// Уведомление ответа не ждёт.
	resp, out = post(t, s, s.Token, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if resp.StatusCode != http.StatusAccepted || out != nil {
		t.Fatalf("notification: status %d, body %v", resp.StatusCode, out)
	}

	_, out = post(t, s, s.Token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	tools := out["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools: %v", tools)
	}
	tool := tools[0].(map[string]any)
	if tool["name"] != "echo" || tool["description"] != "echo the input" || tool["inputSchema"].(map[string]any)["type"] != "object" {
		t.Fatalf("tool: %v", tool)
	}

	_, out = post(t, s, s.Token, `{"jsonrpc":"2.0","id":3,"method":"ping"}`)
	if _, ok := out["result"]; !ok {
		t.Fatalf("ping: %v", out)
	}
}

// claude сперва спрашивает server/discover; незнакомый метод — ошибка JSON-RPC,
// после неё клиент переходит к initialize.
func TestUnknownMethodIsAnError(t *testing.T) {
	s := start(t, nil)
	_, out := post(t, s, s.Token, `{"jsonrpc":"2.0","id":7,"method":"server/discover","params":{}}`)
	e, ok := out["error"].(map[string]any)
	if !ok || e["code"].(float64) != -32601 || out["id"].(float64) != 7 {
		t.Fatalf("unknown method: %v", out)
	}
	resp, _ := post(t, s, s.Token, `not json`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("broken body: status %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, s.URL, nil)
	req.Header.Set("Authorization", "Bearer "+s.Token)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET: status %d, want 405", r.StatusCode)
	}
}

func TestToolCallReachesHandler(t *testing.T) {
	var got Call
	s := start(t, func(ctx context.Context, c Call) Result {
		got = c
		return Result{Content: "done: " + string(c.Input), IsError: true}
	})
	_, out := post(t, s, s.Token, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo","arguments":{"a":1},`+
		`"_meta":{"claudecode/toolUseId":"toolu_1","progressToken":2}}}`)
	if got.Name != "echo" || got.ToolUseID != "toolu_1" || string(got.Input) != `{"a":1}` {
		t.Fatalf("handler got %+v", got)
	}
	res := out["result"].(map[string]any)
	if res["isError"] != true {
		t.Fatalf("isError lost: %v", res)
	}
	content := res["content"].([]any)[0].(map[string]any)
	if content["type"] != "text" || content["text"] != `done: {"a":1}` {
		t.Fatalf("content: %v", content)
	}

	// Без аргументов вход — пустой объект, а не null.
	post(t, s, s.Token, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"echo"}}`)
	if string(got.Input) != `{}` {
		t.Fatalf("input without arguments: %q", got.Input)
	}
}

// codex-subscription 2.1: codex шлёт номер вызова в _meta.callId, а не в
// claudecode/toolUseId; при обоих — берётся toolUseId, ни одного — пусто.
func TestCallIDFallback(t *testing.T) {
	var got Call
	s := start(t, func(ctx context.Context, c Call) Result {
		got = c
		return Result{Content: "ok"}
	})
	// Только callId (codex): номер доходит до обработчика.
	_, _ = post(t, s, s.Token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{},"_meta":{"callId":"item_3"}}}`)
	if got.ToolUseID != "item_3" {
		t.Fatalf("callId %q, want item_3", got.ToolUseID)
	}
	// Оба: toolUseId важнее.
	_, _ = post(t, s, s.Token, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{},"_meta":{"claudecode/toolUseId":"toolu_1","callId":"item_3"}}}`)
	if got.ToolUseID != "toolu_1" {
		t.Fatalf("toolUseId %q, want toolu_1", got.ToolUseID)
	}
	// Ни одного: пусто, вызов идёт.
	_, _ = post(t, s, s.Token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{},"_meta":{"callId":null}}}`)
	if got.ToolUseID != "" {
		t.Fatalf("empty callId %q, want empty", got.ToolUseID)
	}
}

// Сценарий 6.2: после хода сервер закрыт — идущий вызов отменён, новые не принимаются.
func TestCloseEndsCallsAndRefusesNew(t *testing.T) {
	entered := make(chan struct{})
	cancelled := make(chan struct{})
	s, err := Start([]Tool{echo}, func(ctx context.Context, c Call) Result {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		return Result{Content: "late"}
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		req, _ := http.NewRequest(http.MethodPost, s.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`))
		req.Header.Set("Authorization", "Bearer "+s.Token)
		if r, err := http.DefaultClient.Do(req); err == nil {
			r.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("call did not reach the handler")
	}
	done := make(chan error, 1)
	go func() { done <- s.Close() }()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("close did not cancel the running call")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("close did not return")
	}
	req, _ := http.NewRequest(http.MethodPost, s.URL, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer "+s.Token)
	if r, err := http.DefaultClient.Do(req); err == nil {
		r.Body.Close()
		t.Fatalf("closed server answered with %d", r.StatusCode)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
}

// Адрес и токен — в файле 0600, а не в аргументах claude (их видно в ps).
func TestConfigFile(t *testing.T) {
	s := start(t, nil)
	dir := t.TempDir()
	path, err := s.WriteConfig(dir, 48*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != dir {
		t.Fatalf("config %s is outside %s", path, dir)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("config mode %v, want 0600", st.Mode().Perm())
	}
	raw, _ := os.ReadFile(path)
	var cfg struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Timeout int64             `json:"timeout"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	f := cfg.MCPServers["fibe"]
	if len(cfg.MCPServers) != 1 || f.Type != "http" || f.URL != s.URL || f.Headers["Authorization"] != "Bearer "+s.Token || f.Timeout != 48*3600*1000 {
		t.Fatalf("config: %s", raw)
	}
	// Файл не переписывает чужой: второй вызов — новый файл.
	again, err := s.WriteConfig(dir, 0)
	if err != nil || again == path {
		t.Fatalf("second config %q, %v", again, err)
	}
}

func TestHugeBodyRefused(t *testing.T) {
	s := start(t, func(ctx context.Context, c Call) Result { return Result{Content: "ran"} })
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"x":"` + strings.Repeat("a", MaxBody) + `"}}}`
	resp, _ := post(t, s, s.Token, big)
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("huge body: status %d, want 413", resp.StatusCode)
	}
}

// chat-images: картинка результата идёт частью image после текста.
func TestToolCallImage(t *testing.T) {
	s := start(t, func(ctx context.Context, c Call) Result {
		return Result{Content: "shot.png: image/png", Image: &Image{MediaType: "image/png", Data: []byte("PNGDATA")}}
	})
	_, out := post(t, s, s.Token, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_file","arguments":{}}}`)
	content := out["result"].(map[string]any)["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("content %v", content)
	}
	text, img := content[0].(map[string]any), content[1].(map[string]any)
	if text["type"] != "text" || text["text"] != "shot.png: image/png" {
		t.Fatalf("text %v", text)
	}
	if img["type"] != "image" || img["mimeType"] != "image/png" || img["data"] != "UE5HREFUQQ==" {
		t.Fatalf("image %v", img)
	}
}
