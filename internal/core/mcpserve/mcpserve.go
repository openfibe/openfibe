// Package mcpserve — MCP-сервер одного хода (add-gui 6.2): отдаёт инструменты
// fibe программе claude. Слушает только 127.0.0.1 на случайном порту, пускает
// только со своим случайным токеном и закрывается вместе с ходом.
//
// Из протокола (streamable HTTP) нужна малая часть: initialize, ping,
// tools/list, tools/call и уведомления — каждый ответ одним JSON, без потока.
package mcpserve

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Name — имя сервера в конфиге claude: инструменты видны как mcp__fibe__<имя>.
const Name = "fibe"

// MaxBody — предел тела запроса.
const MaxBody = 8 << 20

// Tool — инструмент, объявленный серверу.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// Call — вызов инструмента; ToolUseID — id блока tool_use в потоке claude, если он его прислал.
type Call struct {
	Name      string
	Input     json.RawMessage
	ToolUseID string
}

// Result — ответ инструмента для модели.
type Result struct {
	Content    string
	IsError    bool
	Image      *Image // картинка после текста (chat-images)
	AfterImage string
}

// Image — картинка результата вызова.
type Image struct {
	MediaType string
	Data      []byte
}

// Handler исполняет вызов; ctx отменяется, когда клиент ушёл или сервер закрыт.
type Handler func(ctx context.Context, c Call) Result

// Server — запущенный сервер.
type Server struct {
	URL   string
	Token string

	tools   []Tool
	handle  Handler
	srv     *http.Server
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	closed  bool
	calls   sync.WaitGroup
	once    sync.Once
	closeEr error
}

// Start запускает сервер с инструментами tools.
func Start(tools []Tool, h Handler) (*Server, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("make mcp token: %w", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for mcp: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		URL:    "http://" + ln.Addr().String() + "/mcp",
		Token:  base64.RawURLEncoding.EncodeToString(raw),
		tools:  tools,
		handle: h,
		ctx:    ctx,
		cancel: cancel,
	}
	if s.tools == nil {
		s.tools = []Tool{}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.serve)
	s.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() { _ = s.srv.Serve(ln) }()
	return s, nil
}

// Close закрывает сервер: идущие вызовы отменяются, новые соединения не принимаются.
func (s *Server) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.cancel()
		s.calls.Wait()
		sctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := s.srv.Shutdown(sctx); err != nil {
			_ = s.srv.Close()
			if !errors.Is(err, context.DeadlineExceeded) {
				s.closeEr = fmt.Errorf("close mcp server: %w", err)
			}
		}
	})
	return s.closeEr
}

// WriteConfig пишет конфиг claude с адресом и токеном в новый файл 0600 в dir.
// timeout — срок одного вызова: claude обрывает и вызов, от которого 300 с нет ни
// ответа, ни хода, а вопрос человеку ждёт дольше (add-gui 6.1).
func (s *Server) WriteConfig(dir string, timeout time.Duration) (string, error) {
	server := map[string]any{"type": "http", "url": s.URL, "headers": map[string]string{"Authorization": "Bearer " + s.Token}}
	if timeout > 0 {
		server["timeout"] = timeout.Milliseconds()
	}
	cfg := map[string]any{"mcpServers": map[string]any{Name: server}}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("build mcp config: %w", err)
	}
	f, err := os.CreateTemp(dir, "mcp-*.json")
	if err != nil {
		return "", fmt.Errorf("create mcp config: %w", err)
	}
	path := f.Name()
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.Write(raw)
	}
	if cErr := f.Close(); err == nil {
		err = cErr
	}
	if err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("write mcp config: %w", err)
	}
	return path, nil
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// authorized — заголовок несёт токен этого сервера.
func (s *Server) authorized(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	// claude заголовка Origin не шлёт; он есть у запроса из страницы браузера.
	if r.Header.Get("Origin") != "" {
		http.Error(w, "requests from web pages are not accepted", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "only POST is supported", http.StatusMethodNotAllowed)
		return
	}
	var req request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBody))
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "request is too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "request is not a JSON-RPC message", http.StatusBadRequest)
		return
	}
	// Уведомление (без id) ответа не ждёт.
	if len(req.ID) == 0 || string(req.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, rerr := s.dispatch(r.Context(), req)
	out := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if rerr != nil {
		out["error"] = rerr
	} else {
		out["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) dispatch(ctx context.Context, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := p.ProtocolVersion
		if version == "" {
			version = "2025-06-18"
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": Name, "version": "1"},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.tools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Meta      struct {
				ToolUseID string          `json:"claudecode/toolUseId"`
				CallID    json.RawMessage `json:"callId"`
			} `json:"_meta"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return nil, &rpcError{Code: -32602, Message: "tools/call needs a tool name"}
		}
		// Номер вызова: у claude — claudecode/toolUseId, у codex — callId.
		toolUseID := p.Meta.ToolUseID
		if toolUseID == "" && len(p.Meta.CallID) > 0 {
			_ = json.Unmarshal(p.Meta.CallID, &toolUseID)
		}
		input := p.Arguments
		if len(input) == 0 || string(input) == "null" {
			input = json.RawMessage(`{}`)
		}
		res := s.call(ctx, Call{Name: p.Name, Input: input, ToolUseID: toolUseID})
		content := []map[string]string{{"type": "text", "text": res.Content}}
		if res.Image != nil {
			content = append(content, map[string]string{"type": "image", "mimeType": res.Image.MediaType,
				"data": base64.StdEncoding.EncodeToString(res.Image.Data)})
		}
		if res.AfterImage != "" {
			content = append(content, map[string]string{"type": "text", "text": res.AfterImage})
		}
		return map[string]any{"content": content, "isError": res.IsError}, nil
	default:
		return nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
}

// call исполняет вызов; закрытие сервера отменяет его контекст и ждёт его конца.
func (s *Server) call(ctx context.Context, c Call) Result {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return Result{Content: "the turn is over", IsError: true}
	}
	s.calls.Add(1)
	s.mu.Unlock()
	defer s.calls.Done()
	if s.handle == nil {
		return Result{Content: "unknown tool: " + c.Name, IsError: true}
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		select {
		case <-s.ctx.Done():
			stop()
		case <-ctx.Done():
		}
	}()
	return s.handle(ctx, c)
}
