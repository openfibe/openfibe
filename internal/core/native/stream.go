package native

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// Потоковый клиент Messages API (дизайн §4.1): тот же POST /v1/messages,
// но "stream": true и разбор SSE на лету. Цикл кандидата клиент не использует.

// Message — сообщение запроса; content — строка или массив блоков.
type Message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// StreamRequest — запрос потокового ответа.
type StreamRequest struct {
	BaseURL   string
	Model     string
	System    string
	MaxTokens int
	Messages  []Message
	Tools     []tools.Spec
}

// StreamEventKind — вид события потока.
type StreamEventKind string

const (
	StreamText      StreamEventKind = "text"
	StreamThinking  StreamEventKind = "thinking"
	StreamToolStart StreamEventKind = "tool_start"
	StreamRetry     StreamEventKind = "retry"
)

// StreamEvent — событие потока; у повтора причина в Text.
type StreamEvent struct {
	Kind     StreamEventKind
	Index    int
	Text     string
	ToolID   string
	ToolName string
}

// StreamUsage — токены ответа.
type StreamUsage struct {
	InputTokens              int
	CacheReadInputTokens     int
	CacheCreationInputTokens int
	OutputTokens             int
}

// StreamReply — законченный ответ: content пригоден для возврата модели как есть.
type StreamReply struct {
	Content    json.RawMessage
	StopReason string
	Usage      StreamUsage
}

// ModelError — отказ модели; Status 0 — ошибка пришла событием потока.
type ModelError struct {
	Status  int
	Type    string
	Message string
}

// Error — текст отказа.
func (e *ModelError) Error() string {
	msg := e.Message
	if e.Type != "" {
		msg = e.Type + ": " + msg
	}
	if e.Status > 0 {
		return fmt.Sprintf("model returned %d: %s", e.Status, msg)
	}
	return "stream error: " + msg
}

// StreamOptions — настройки потокового клиента; нули — как у Options.
type StreamOptions struct {
	HTTPClient  *http.Client
	RetryDelays []time.Duration
}

// StreamClient — клиент потокового Messages API; состояние только для чтения после New.
type StreamClient struct {
	httpClient  *http.Client
	retryDelays []time.Duration
}

// NewStreamClient создаёт клиент с умолчаниями для нулевых полей StreamOptions.
func NewStreamClient(opts StreamOptions) *StreamClient {
	c := &StreamClient{httpClient: opts.HTTPClient, retryDelays: opts.RetryDelays}
	if c.httpClient == nil {
		c.httpClient = &http.Client{}
	}
	if c.retryDelays == nil {
		c.retryDelays = defaultRetryDelays
	}
	return c
}

// streamPayload — тело потокового запроса.
type streamPayload struct {
	Model     string       `json:"model"`
	MaxTokens int          `json:"max_tokens"`
	System    string       `json:"system"`
	Messages  []Message    `json:"messages"`
	Tools     []tools.Spec `json:"tools"`
	Stream    bool         `json:"stream"`
}

// Send читает потоковый ответ; onEvent может быть nil.
// Повтор — при сбое транспорта, 5xx, 429, обрыве до message_stop, событии error
// вида overloaded_error и api_error и неразбираемом input инструмента.
// Отмена контекста — сразу, без повтора.
func (c *StreamClient) Send(ctx context.Context, req StreamRequest, onEvent func(StreamEvent)) (StreamReply, error) {
	body, err := json.Marshal(streamPayload{
		Model:     req.Model,
		MaxTokens: req.MaxTokens,
		System:    req.System,
		Messages:  req.Messages,
		Tools:     req.Tools,
		Stream:    true,
	})
	if err != nil {
		return StreamReply{}, fmt.Errorf("build stream request: %w", err)
	}
	endpoint := strings.TrimRight(req.BaseURL, "/") + "/v1/messages"
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return StreamReply{}, fmt.Errorf("stream request: %w", err)
		}
		reply, err, retryable := c.streamOnce(ctx, endpoint, body, onEvent)
		if err == nil || !retryable {
			return reply, err
		}
		if attempt >= len(c.retryDelays) {
			return StreamReply{}, err
		}
		// Перед повтором наблюдатель получает причину и отбрасывает показанное.
		if onEvent != nil {
			onEvent(StreamEvent{Kind: StreamRetry, Text: err.Error()})
		}
		// Пауза повтора прерывается контекстом.
		timer := time.NewTimer(c.retryDelays[attempt])
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return StreamReply{}, fmt.Errorf("stream request: %w", ctx.Err())
		}
	}
}

// streamOnce делает один запрос; retryable говорит, можно ли повторить.
func (c *StreamClient) streamOnce(ctx context.Context, endpoint string, body []byte, onEvent func(StreamEvent)) (StreamReply, error, bool) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return StreamReply{}, fmt.Errorf("stream request: %w", err), false
	}
	httpReq.Header.Set("content-type", "application/json")
	httpReq.Header.Set("anthropic-version", anthropicVersion)
	httpReq.Header.Set("x-api-key", "local")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return StreamReply{}, fmt.Errorf("stream request: %w", ctx.Err()), false
		}
		return StreamReply{}, fmt.Errorf("stream request: %w", err), true
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		me := modelErrorFromBody(resp.StatusCode, data)
		retryable := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		return StreamReply{}, me, retryable
	}
	return parseStream(ctx, resp.Body, onEvent)
}

// modelErrorFromBody разбирает отказ: JSON вида {"error": ...}
// или превью тела при другой форме.
func modelErrorFromBody(status int, data []byte) *ModelError {
	var parsed struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &parsed) == nil && (parsed.Error.Type != "" || parsed.Error.Message != "") {
		return &ModelError{Status: status, Type: parsed.Error.Type, Message: parsed.Error.Message}
	}
	return &ModelError{Status: status, Message: bodyPreview(data)}
}

// --- разбор SSE -----------------------------------------------------------------

// streamError — сбой разбора потока с признаком повторимости.
type streamError struct {
	err       error
	retryable bool
}

// streamBlock — состояние блока потока.
type streamBlock struct {
	kind      string
	id        string
	name      string
	text      strings.Builder
	thinking  strings.Builder
	input     strings.Builder
	hadInput  bool
	signature string
}

// streamUsage — числовые поля usage; отсутствующие поля итог не меняют.
type streamUsage struct {
	InputTokens              *int `json:"input_tokens"`
	CacheReadInputTokens     *int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens *int `json:"cache_creation_input_tokens"`
	OutputTokens             *int `json:"output_tokens"`
}

// applyUsage накладывает присутствующие поля d на итог u.
func applyUsage(u StreamUsage, d *streamUsage) StreamUsage {
	if d == nil {
		return u
	}
	if d.InputTokens != nil {
		u.InputTokens = *d.InputTokens
	}
	if d.CacheReadInputTokens != nil {
		u.CacheReadInputTokens = *d.CacheReadInputTokens
	}
	if d.CacheCreationInputTokens != nil {
		u.CacheCreationInputTokens = *d.CacheCreationInputTokens
	}
	if d.OutputTokens != nil {
		u.OutputTokens = *d.OutputTokens
	}
	return u
}

// streamEventData — огибающая события потока; незнакомые поля игнорируются.
type streamEventData struct {
	Type         string              `json:"type"`
	Index        int                 `json:"index"`
	Message      *streamStartMessage `json:"message"`
	ContentBlock *streamStartBlock   `json:"content_block"`
	Delta        *streamDelta        `json:"delta"`
	Usage        *streamUsage        `json:"usage"`
	Err          *streamErrBody      `json:"error"`
}

type streamStartMessage struct {
	Usage *streamUsage `json:"usage"`
}

type streamStartBlock struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type streamDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Thinking    string `json:"thinking"`
	PartialJSON string `json:"partial_json"`
	Signature   string `json:"signature"`
	StopReason  string `json:"stop_reason"`
}

type streamErrBody struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// streamParser — состояние разбора одного потока.
type streamParser struct {
	blocks     []*streamBlock
	usage      StreamUsage
	stopReason string
	sawStop    bool
	emit       func(StreamEvent)
}

// feed разбирает одну строку data; незнакомые события и виды кусков пропускаются.
func (p *streamParser) feed(line string) *streamError {
	var ev streamEventData
	if json.Unmarshal([]byte(line), &ev) != nil {
		return nil
	}
	switch ev.Type {
	case "message_start":
		if ev.Message != nil {
			p.usage = applyUsage(p.usage, ev.Message.Usage)
		}
	case "content_block_start":
		if ev.ContentBlock == nil {
			return nil
		}
		block := &streamBlock{kind: ev.ContentBlock.Type}
		switch block.kind {
		case "thinking", "text":
		case "tool_use":
			block.id = ev.ContentBlock.ID
			block.name = ev.ContentBlock.Name
			p.emit(StreamEvent{Kind: StreamToolStart, Index: ev.Index, ToolID: block.id, ToolName: block.name})
		default:
			return nil // незнакомый блок пропускаем
		}
		for len(p.blocks) <= ev.Index {
			p.blocks = append(p.blocks, nil)
		}
		p.blocks[ev.Index] = block
	case "content_block_delta":
		if ev.Delta == nil || ev.Index < 0 || ev.Index >= len(p.blocks) || p.blocks[ev.Index] == nil {
			return nil
		}
		b := p.blocks[ev.Index]
		switch ev.Delta.Type {
		case "text_delta":
			b.text.WriteString(ev.Delta.Text)
			p.emit(StreamEvent{Kind: StreamText, Index: ev.Index, Text: ev.Delta.Text})
		case "thinking_delta":
			b.thinking.WriteString(ev.Delta.Thinking)
			p.emit(StreamEvent{Kind: StreamThinking, Index: ev.Index, Text: ev.Delta.Thinking})
		case "signature_delta":
			b.signature += ev.Delta.Signature
		case "input_json_delta":
			b.input.WriteString(ev.Delta.PartialJSON)
			b.hadInput = true
		}
	case "message_delta":
		if ev.Delta != nil && ev.Delta.StopReason != "" {
			p.stopReason = ev.Delta.StopReason
		}
		p.usage = applyUsage(p.usage, ev.Usage)
	case "message_stop":
		p.sawStop = true
	case "error":
		typ, msg := "", ""
		if ev.Err != nil {
			typ, msg = ev.Err.Type, ev.Err.Message
		}
		retryable := typ == "overloaded_error" || typ == "api_error"
		return &streamError{err: &ModelError{Type: typ, Message: msg}, retryable: retryable}
	}
	return nil
}

// reply собирает Content из блоков после message_stop.
func (p *streamParser) reply() (StreamReply, *streamError) {
	blocks := make([]json.RawMessage, 0, len(p.blocks))
	for _, b := range p.blocks {
		if b == nil {
			continue
		}
		var raw json.RawMessage
		switch b.kind {
		case "thinking":
			raw, _ = json.Marshal(struct {
				Type      string `json:"type"`
				Thinking  string `json:"thinking"`
				Signature string `json:"signature"`
			}{"thinking", b.thinking.String(), b.signature})
		case "text":
			raw, _ = json.Marshal(struct {
				Type string `json:"type"`
				Text string `json:"text"`
			}{"text", b.text.String()})
		case "tool_use":
			input := json.RawMessage("{}")
			if b.hadInput {
				input = json.RawMessage(b.input.String())
			}
			if b.hadInput && !json.Valid(input) {
				if p.stopReason == "max_tokens" {
					continue // незаконченный вызов отбрасываем, повтора нет
				}
				return StreamReply{}, &streamError{err: errors.New("tool input is not valid JSON"), retryable: true}
			}
			if p.stopReason == "max_tokens" && !b.hadInput {
				continue
			}
			raw, _ = json.Marshal(struct {
				Type  string          `json:"type"`
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			}{"tool_use", b.id, b.name, input})
		}
		blocks = append(blocks, raw)
	}
	content, err := json.Marshal(blocks)
	if err != nil {
		return StreamReply{}, &streamError{err: fmt.Errorf("build stream content: %w", err)}
	}
	return StreamReply{Content: content, StopReason: p.stopReason, Usage: p.usage}, nil
}

// parseStream читает поток SSE до message_stop; строка длиннее
// maxResponseBytes обрывает поток.
func parseStream(ctx context.Context, body io.Reader, onEvent func(StreamEvent)) (StreamReply, error, bool) {
	p := &streamParser{emit: func(ev StreamEvent) {
		if onEvent != nil {
			onEvent(ev)
		}
	}}
	reader := bufio.NewReader(body) // строка потока может быть мегабайты длины
	for {
		if err := ctx.Err(); err != nil {
			return StreamReply{}, fmt.Errorf("stream request: %w", err), false
		}
		line, readErr := reader.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if len(line) > maxResponseBytes {
			return StreamReply{}, errors.New("stream line exceeds the size limit"), false
		}
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			if se := p.feed(strings.TrimPrefix(data, " ")); se != nil {
				return StreamReply{}, se.err, se.retryable
			}
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return StreamReply{}, fmt.Errorf("stream request: %w", ctx.Err()), false
			}
			if !errors.Is(readErr, io.EOF) {
				return StreamReply{}, fmt.Errorf("stream read: %w", readErr), true
			}
			break
		}
	}
	if !p.sawStop {
		// Обрыв до message_stop повторяем.
		return StreamReply{}, errors.New("stream ended before message_stop"), true
	}
	reply, se := p.reply()
	if se != nil {
		return StreamReply{}, se.err, se.retryable
	}
	return reply, nil, false
}
