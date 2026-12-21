package persistent

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/mcpserve"
)

type request struct {
	Key, Thread             string
	Action, Operation, Tool string
	Input                   json.RawMessage
}
type wireRequest struct {
	request
	Epoch string
}

type arguments struct {
	Action, Operation, Tool string
	Input                   json.RawMessage
}
type rpc struct {
	epoch  string // поколение берём только из локального файла при старте помощника
	ID     json.RawMessage
	Method string
	Params struct {
		Name            string
		Arguments       arguments
		RequestID       json.RawMessage
		ProtocolVersion string
		Meta            struct {
			Thread string `json:"threadId"`
			Turn   struct {
				Thread string `json:"thread_id"`
			} `json:"x-codex-turn-metadata"`
		} `json:"_meta"`
	}
}

func failure(reason string) mcpserve.Result { return mcpserve.Result{IsError: true, Content: reason} }

func (s *Service) serve(parent context.Context, c net.Conn) {
	defer c.Close()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if c.SetReadDeadline(time.Now().Add(10*time.Second)) != nil {
		return
	}
	var q wireRequest
	if json.NewDecoder(io.LimitReader(c, 2*mcpserve.MaxBody)).Decode(&q) != nil {
		return
	}
	if c.SetReadDeadline(time.Time{}) != nil {
		return
	}
	// Один запрос на соединение. EOF прерывает ожидание карточки и исполнение.
	go func() {
		// Decoder мог оставить перевод строки в сокете. Отмена только при разрыве.
		_, _ = io.Copy(io.Discard, c)
		cancel()
	}()
	res := s.dispatch(ctx, q, q.Epoch != "" && s.trustedPeer(c))
	if c.SetWriteDeadline(time.Now().Add(15*time.Second)) != nil {
		return
	}
	if err := json.NewEncoder(c).Encode(res); err != nil {
		return
	}
}

type record struct{ Hash, State string }

// Не сохраняем аргументы, вывод команды или пути в журнале транспорта.
func (s *Service) handle(ctx context.Context, q request) mcpserve.Result {
	return s.dispatch(ctx, wireRequest{request: q}, false)
}

func (s *Service) dispatch(ctx context.Context, wire wireRequest, verified bool) mcpserve.Result {
	q := wire.request
	if wire.Epoch != "" {
		s.mu.Lock()
		stale := wire.Epoch != s.saved.Epoch
		s.mu.Unlock()
		if stale {
			return failure(restartCodex.Error())
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	a := &clientCall{cancel: cancel}
	defer func() { cancel(); s.mu.Lock(); delete(s.active, a); s.mu.Unlock() }()
	var b Binding
	var msg string
	if verified && q.Action != "pair" {
		var err error
		b, err = s.automatic(ctx, q, wire.Epoch, a)
		if err != nil {
			if errors.Is(err, denied) {
				return failure("open the original OpenFibe Codex chat or use manual pairing if the worktree changed")
			}
			return failure(err.Error())
		}
	} else {
		b, msg = s.authorize(q, a, wire.Epoch)
	}
	if msg != "" {
		if q.Action == "pair" && msg != denied.Error() && msg != restartCodex.Error() {
			return mcpserve.Result{Content: msg}
		}
		return failure(msg)
	}
	if !verified {
		current, e := s.backend.Identify(ctx, b.Session, b.Thread)
		if e != nil || current != b {
			return failure(denied.Error())
		}
	}
	switch q.Action {
	case "list":
		r, e := s.backend.Invoke(ctx, b, mcpserve.Call{})
		if e != nil {
			return failure("chat tools unavailable")
		}
		return r
	case "call", "status":
	default:
		return failure("use pair, list, call or status")
	}
	if len(q.Operation) < 8 || len(q.Operation) > 128 {
		return failure("provide a unique operation identifier of 8 to 128 characters")
	}
	scope, _ := json.Marshal([]string{b.Session, b.Generation, q.Operation})
	path := filepath.Join(s.dir, "op-"+digest(scope))
	// Отсутствующий Input при передаче через JSON становится null.
	if len(q.Input) == 0 || string(q.Input) == "null" {
		q.Input = json.RawMessage("{}")
	}
	h := digest(append([]byte(q.Tool+"\x00"), q.Input...))
	// Один ID всегда попадает под один замок, независимо от сеанса клиента.
	stripe := sha256.Sum256(scope)
	lock := &s.journal[int(stripe[0])%len(s.journal)]
	lock.Lock()
	raw, e := os.ReadFile(path)
	if e == nil {
		lock.Unlock()
		var rec record
		if json.Unmarshal(raw, &rec) != nil {
			return failure("check operation history")
		}
		if q.Action == "call" && rec.Hash != h {
			return failure("operation identifier already used with different arguments")
		}
		return mcpserve.Result{Content: rec.State, IsError: rec.State != "completed"}
	}
	if !errors.Is(e, os.ErrNotExist) || q.Action == "status" || q.Tool == "" || ctx.Err() != nil {
		lock.Unlock()
		return failure("operation unavailable")
	}
	save := func(status string) error {
		data, _ := json.Marshal(record{h, status})
		return replace(path, data, nil)
	}
	e = save("pending or interrupted: check chat history before any further action")
	lock.Unlock()
	if e != nil {
		return failure("reserve operation")
	}
	r, e := s.backend.Invoke(ctx, b, mcpserve.Call{Name: q.Tool, Input: q.Input, ToolUseID: "remote-" + digest(scope)})
	status := "completed"
	if errors.Is(e, ErrRejected) {
		reason := "check the chat mode, tool and availability"
		if errors.Is(e, ErrBusy) {
			reason = ErrBusy.Error()
		}
		status = "rejected before execution: " + reason + ", then use a new operation ID"
		r = failure(status)
	} else if e != nil {
		status = "interrupted: check chat history"
		r = failure(status)
	} else if r.IsError {
		status = "tool_error: check chat history"
	}
	if save(status) != nil {
		return failure("check operation history before continuing")
	}
	return r
}

func forward(ctx context.Context, home, key string, q rpc) mcpserve.Result {
	p := q.Params
	if p.Name != "openfibe" || p.Meta.Thread == "" || p.Meta.Thread != p.Meta.Turn.Thread {
		return failure(denied.Error())
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	c, e := d.DialContext(ctx, "unix", filepath.Join(directory(home), "mcp.sock"))
	if e != nil {
		return failure("open OpenFibe and check MCP settings")
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	a := p.Arguments
	req := wireRequest{request: request{Key: key, Thread: p.Meta.Thread, Action: a.Action, Operation: a.Operation, Tool: a.Tool, Input: a.Input}, Epoch: q.epoch}
	var res mcpserve.Result
	if json.NewEncoder(c).Encode(req) != nil || json.NewDecoder(c).Decode(&res) != nil {
		return failure("connection lost: check operation status before retrying")
	}
	return res
}

func tool() mcpserve.Tool {
	return mcpserve.Tool{Name: "openfibe", Description: "Use list to discover tools in this OpenFibe chat. Codex connects automatically. Only use pair for manual setup when requested by the user. Show the code to the user. For call, pass tool, input and a new unique operation ID. After a lost response use status with that same operation ID. Only retry with a new ID after an explicit rejection before execution. Never repeat an uncertain operation.", InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["pair","list","call","status"]},"operation":{"type":"string"},"tool":{"type":"string"},"input":{"type":"object"}},"required":["action"],"additionalProperties":false}`)}
}

func result(r mcpserve.Result) any {
	parts := []any{map[string]string{"type": "text", "text": r.Content}}
	if r.Image != nil {
		parts = append(parts, map[string]any{"type": "image", "mimeType": r.Image.MediaType, "data": r.Image.Data})
		if r.AfterImage != "" {
			parts = append(parts, map[string]string{"type": "text", "text": r.AfterImage})
		}
	}
	return map[string]any{"content": parts, "isError": r.IsError}
}

// Bridge обслуживает stdio без обращения к БД и без запуска окна.
func Bridge(home string, in io.Reader, out io.Writer) error {
	key := fmt.Sprintf("%x", randBytes(32))
	var registration struct{ Epoch string }
	if data, e := os.ReadFile(filepath.Join(directory(home), "state.json")); e == nil {
		if json.Unmarshal(data, &registration) != nil {
			registration.Epoch = ""
		}
	}
	reader := bufio.NewReaderSize(in, 64<<10)
	enc := json.NewEncoder(out)
	var mu sync.Mutex
	var wg sync.WaitGroup
	active := map[string]context.CancelFunc{}
	ctx, stop := context.WithCancel(context.Background())
	defer func() { stop(); wg.Wait() }()
	reply := func(id json.RawMessage, value any, code int) error {
		a := map[string]any{"jsonrpc": "2.0", "id": id}
		if code != 0 {
			a["error"] = map[string]any{"code": code, "message": "invalid or unsupported request"}
		} else {
			a["result"] = value
		}
		return enc.Encode(a)
	}
	for {
		line, tooLarge, readErr := frame(reader)
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return fmt.Errorf("read MCP frame: %w", readErr)
		}
		var q rpc
		if tooLarge || json.Unmarshal(line, &q) != nil {
			code := -32602
			if !json.Valid(line) {
				code = -32700
				q.ID = nil
			}
			mu.Lock()
			err := reply(q.ID, nil, code)
			mu.Unlock()
			if err != nil {
				return fmt.Errorf("send MCP error: %w", err)
			}
			continue
		}
		mu.Lock()
		if q.Method == "notifications/cancelled" {
			if cancel := active[string(q.Params.RequestID)]; cancel != nil {
				cancel()
			}
		}
		if len(q.ID) == 0 {
			mu.Unlock()
			continue
		}
		var v any
		code := 0
		switch q.Method {
		case "initialize":
			v = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": struct{}{}}, "serverInfo": map[string]string{"name": serverName, "version": "1"}}
		case "ping":
			v = struct{}{}
		case "tools/list":
			v = map[string]any{"tools": []mcpserve.Tool{tool()}}
		case "tools/call":
			id := string(q.ID)
			if active[id] != nil || len(active) >= 16 {
				code = -32600
				break
			}
			call, cancel := context.WithTimeout(ctx, time.Hour)
			active[id] = cancel
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer cancel()
				q.epoch = registration.Epoch
				r := forward(call, home, key, q)
				mu.Lock()
				defer mu.Unlock()
				delete(active, id)
				if reply(q.ID, result(r), 0) != nil {
					stop()
				}
			}()
			mu.Unlock()
			continue
		default:
			code = -32601
		}
		err := reply(q.ID, v, code)
		mu.Unlock()
		if err != nil {
			return fmt.Errorf("send MCP response: %w", err)
		}
	}
}

// Дочитываем слишком длинную строку до конца, не теряя ключ и остальные вызовы.
func frame(r *bufio.Reader) ([]byte, bool, error) {
	var line []byte
	large := false
	for {
		part, e := r.ReadSlice('\n')
		if len(line)+len(part) > mcpserve.MaxBody+1 {
			large = true
			line = nil
		}
		if !large {
			line = append(line, part...)
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		if e == io.EOF && (len(line) > 0 || large) {
			e = nil
		}
		return line, large, e
	}
}
