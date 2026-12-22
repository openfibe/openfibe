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
	"net/http/httptrace"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/timing"
)

// Потоковый клиент Messages API для диалога (add-gui, design §4.1).
// Цикл кандидата его не использует.

// Message — сообщение диалога; content — строка или массив блоков.
type Message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// StreamRequest — один запрос к модели.
type StreamRequest struct {
	Effort    string
	BaseURL   string
	Model     string
	System    string
	MaxTokens int
	Messages  []Message
	Tools     []tools.Spec
	// Format — формат API: "" и "anthropic" — Messages, "openai" — Chat Completions.
	Format string
	// APIKey — ключ сервиса; "" — без ключа (стенд, свой сервер).
	APIKey string
	// WebSearch — добавить серверный поиск web_search (chat-web, design §2); только формат anthropic.
	WebSearch bool
	// Session — номер разговора; уходит заголовком x-opencode-session только адресу OpenCode (opencode-go, design §1).
	Session string
	// OnAttempt сообщает намерение, отправку, части расхода и итог.
	OnAttempt func(StreamAttempt)
}

// StreamAttempt — исход одной отправки транспорта: Sent — запрос достиг
// сервера; Uncertain — сбой на связи, отправка не подтверждена; Usage —
// доступные к этому моменту части usage; Seen — presence их полей;
// Err — причина сбоя (nil — успех).
type StreamAttempt struct {
	Start, Progress bool
	Sent            bool
	Uncertain       bool
	Usage           StreamUsage
	Seen            UsageSeen
	Err             error
}

// webSearchTool — серверный поиск Anthropic: базовая версия без динамической
// фильтрации, до 5 поисков на запрос (chat-web, решения 1–2).
type webSearchTool struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	MaxUses int    `json:"max_uses"`
}

// anthropicTools — инструменты fibe и, по запросу, серверный поиск после них.
func anthropicTools(req StreamRequest) []any {
	out := make([]any, 0, len(req.Tools)+1)
	for _, t := range req.Tools {
		out = append(out, t)
	}
	if req.WebSearch {
		out = append(out, webSearchTool{Type: "web_search_20250305", Name: "web_search", MaxUses: 5})
	}
	return out
}

// StreamEventKind — вид события потока.
type StreamEventKind string

const (
	StreamText      StreamEventKind = "text"
	StreamThinking  StreamEventKind = "thinking"
	StreamToolStart StreamEventKind = "tool_start"
	// StreamRetry — ответ запрашивается заново: показанная часть недействительна.
	StreamRetry StreamEventKind = "retry"
)

// StreamEvent — часть ответа; Text — кусок текста, рассуждений или причина повтора.
type StreamEvent struct {
	Kind     StreamEventKind
	Index    int
	Text     string
	ToolID   string
	ToolName string
}

// StreamUsage — токены ответа; вход из кэша в InputTokens не входит.
type StreamUsage struct {
	InputTokens              int `json:"input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	// ServerToolUse — серверные инструменты ответа; учёт считает поиски по истории (chat-web, design §9).
	ServerToolUse struct {
		WebSearchRequests int `json:"web_search_requests"`
	} `json:"server_tool_use"`
}

// UsageSeen — признаки presence полей usage источника: отсутствие поля и
// явный ноль различимы на границе приёмника (complete-token-accounting).
type UsageSeen struct {
	Input, CacheRead, CacheCreation, Output bool
}

// StreamReply — законченный ответ; Content возвращается модели как есть.
type StreamReply struct {
	Model         string // из метаданных ответа
	modelConflict bool
	Content       json.RawMessage
	StopReason    string
	Usage         StreamUsage
	// Seen — какие поля usage прислал источник (Presence).
	Seen UsageSeen
	// Retried — расход прежних неудачных отправок этого запроса (повторы).
	Retried StreamUsage
}

// addStreamUsage прибавляет b к a по каждому полю.
func addStreamUsage(a *StreamUsage, b StreamUsage) {
	a.InputTokens += b.InputTokens
	a.CacheReadInputTokens += b.CacheReadInputTokens
	a.CacheCreationInputTokens += b.CacheCreationInputTokens
	a.OutputTokens += b.OutputTokens
}

// ModelError — отказ сервера модели; Status 0 — отказ пришёл событием потока.
type ModelError struct {
	Status  int
	Type    string
	Message string
}

func (e *ModelError) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("model stream error %s: %s", e.Type, e.Message)
	}
	return fmt.Sprintf("model returned %d: %s", e.Status, e.Message)
}

// StreamOptions — настройки клиента; нулевые значения — как у Options.
type StreamOptions struct {
	HTTPClient  *http.Client
	RetryDelays []time.Duration
	// Version — версия программы для имени клиента; "" — openfibe/dev (opencode-go, design §3).
	Version string
}

// StreamClient — потоковый клиент; состояние только для чтения.
type StreamClient struct {
	httpClient  *http.Client
	retryDelays []time.Duration
	userAgent   string
}

// NewStreamClient создаёт клиент.
func NewStreamClient(opts StreamOptions) *StreamClient {
	c := &StreamClient{httpClient: opts.HTTPClient, retryDelays: opts.RetryDelays, userAgent: UserAgent(opts.Version)}
	if c.httpClient == nil {
		c.httpClient = &http.Client{}
	}
	if c.retryDelays == nil {
		c.retryDelays = defaultRetryDelays
	}
	return c
}

// Send запрашивает ответ и сообщает о его частях по мере поступления. onEvent может быть nil.
func (c *StreamClient) Send(ctx context.Context, req StreamRequest, onEvent func(StreamEvent)) (StreamReply, error) {
	if onEvent == nil {
		onEvent = func(StreamEvent) {}
	}
	// Забытый номер падает здесь, а не ответом сервиса (opencode-go, design §1).
	if isOpenCode(req.BaseURL) && req.Session == "" {
		return StreamReply{}, errors.New("model request: session id is not set")
	}
	if req.Format == formatOpenAI {
		body, err := openAIBody(req)
		if err != nil {
			return StreamReply{}, err
		}
		return c.send(ctx, strings.TrimRight(req.BaseURL, "/")+"/chat/completions", req, body, readOpenAIStream, onEvent)
	}
	var output map[string]string
	if req.Effort != "" {
		output = map[string]string{"effort": req.Effort}
	}
	body, err := json.Marshal(struct {
		OutputConfig map[string]string `json:"output_config,omitempty"`
		Model        string            `json:"model"`
		MaxTokens    int               `json:"max_tokens"`
		System       string            `json:"system,omitempty"`
		Messages     []Message         `json:"messages"`
		Tools        []any             `json:"tools,omitempty"`
		Stream       bool              `json:"stream"`
	}{output, req.Model, req.MaxTokens, req.System, req.Messages, anthropicTools(req), true})
	if err != nil {
		return StreamReply{}, fmt.Errorf("build model request: %w", err)
	}
	return c.send(ctx, strings.TrimRight(req.BaseURL, "/")+"/v1/messages", req, body, readStream, onEvent)
}

// readFunc читает поток ответа; второй результат — имеет ли смысл повтор.
type readFunc func(r io.Reader, onEvent func(StreamEvent)) (StreamReply, bool, error)

// send выполняет запрос с повторами. При сбое вместе с ошибкой возвращается
// частично собранный ответ: usage уже полученных байтов не теряется
// (complete-token-accounting «Обрыв потока»).
func (c *StreamClient) send(ctx context.Context, endpoint string, req StreamRequest, body []byte, read readFunc, onEvent func(StreamEvent)) (out StreamReply, _ error) {
	var retried StreamUsage
	defer func() { out.Retried = retried }()
	for attempt := 0; ; attempt++ {
		// Отмена до отправки не создаёт обращения: граница транспорта
		// сообщает отправку без Sent и Uncertain.
		if req.OnAttempt != nil && ctx.Err() != nil {
			req.OnAttempt(StreamAttempt{Err: ctx.Err()})
			return StreamReply{}, fmt.Errorf("model request interrupted: %w", ctx.Err())
		}
		requestCtx, end := timing.Begin(ctx, "request")
		_, first := timing.Begin(requestCtx, "first_data")
		noteFirst := sync.OnceFunc(func() { first("ok") })
		reply, retryable, err := c.attempt(requestCtx, endpoint, req, body, read, func(ev StreamEvent) { noteFirst(); onEvent(ev) })
		first(timing.Result(ctx, err))
		end(timing.Result(ctx, err))
		err = hideKey(err, req.APIKey)
		if err == nil {
			return reply, nil
		}
		// Отмена важнее причины сбоя: оборванный ею запрос не повторяется.
		if ctx.Err() != nil {
			return reply, fmt.Errorf("model request interrupted: %w", ctx.Err())
		}
		if !retryable || attempt >= len(c.retryDelays) {
			return reply, err
		}
		_, backoff := timing.Begin(ctx, "retry")
		timer := time.NewTimer(c.retryDelays[attempt])
		select {
		case <-timer.C:
			backoff("ok")
			// Расход неудачной отправки уходит в Retried только при повторе:
			// на отмене в паузе он уже вернётся в Usage ответа.
			addStreamUsage(&retried, reply.Usage)
		case <-ctx.Done():
			timer.Stop()
			backoff("cancelled")
			return reply, fmt.Errorf("model request interrupted: %w", ctx.Err())
		}
		onEvent(StreamEvent{Kind: StreamRetry, Text: err.Error()})
	}
}

// attempt выполняет один запрос; второй результат — имеет ли смысл повтор.
// Граница транспорта (req.OnAttempt) сообщает исход каждой отправки.
func (c *StreamClient) attempt(ctx context.Context, endpoint string, req StreamRequest, body []byte, read readFunc, onEvent func(StreamEvent)) (StreamReply, bool, error) {
	note := func(sa StreamAttempt) {
		if req.OnAttempt != nil {
			req.OnAttempt(sa)
		}
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		note(StreamAttempt{Err: err})
		return StreamReply{}, false, fmt.Errorf("model request: %w", err)
	}
	httpReq.Header.Set("content-type", "application/json")
	setAPIHeaders(httpReq.Header, req.BaseURL, req.Format, req.APIKey)
	// Номер разговора и имя клиента получает только адрес OpenCode (opencode-go, design §1).
	if isOpenCode(req.BaseURL) {
		httpReq.Header.Set("x-opencode-session", req.Session)
		httpReq.Header.Set("User-Agent", c.userAgent)
	}
	resp, err := sendObserved(keyedClient(c.httpClient, req.APIKey), httpReq, req.OnAttempt)
	if err != nil {
		return StreamReply{}, !errors.Is(err, errForeignRedirect), fmt.Errorf("model request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		retryable := resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		se := statusError(resp.StatusCode, data, req.APIKey)
		noteBody(data, note)
		note(StreamAttempt{Sent: true, Err: se})
		// Usage тела ошибки — расход этой отправки.
		failed, _ := bodyUsage(data)
		return StreamReply{Usage: failed.Usage, Seen: failed.Seen}, retryable, se
	}
	reply, retryable, rerr := read(usageReader{resp.Body, note}, onEvent)
	note(StreamAttempt{Sent: true, Err: rerr})
	return reply, retryable, rerr
}

// statusError разбирает тело отказа: {"error":{…}} или, как у Gemini, массив
// таких объектов; тело без известной формы идёт в текст как есть.
// Ключ key из тела вырезается.
func statusError(status int, data []byte, key string) *ModelError {
	// До обрезки длинного тела: иначе на её границе осталась бы часть ключа.
	data = []byte(redactKey(string(data), key))
	type apiError struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	var parsed apiError
	if json.Unmarshal(data, &parsed) == nil && parsed.Error.Message != "" {
		return &ModelError{Status: status, Type: parsed.Error.Type, Message: parsed.Error.Message}
	}
	var list []apiError
	if json.Unmarshal(data, &list) == nil && len(list) > 0 && list[0].Error.Message != "" {
		return &ModelError{Status: status, Type: list[0].Error.Type, Message: list[0].Error.Message}
	}
	return &ModelError{Status: status, Message: bodyPreview(data)}
}

// streamBlock — собираемый блок ответа.
type streamBlock struct {
	fields map[string]json.RawMessage
	kind   string
	text   strings.Builder // текст или рассуждения
	sign   strings.Builder // подпись рассуждений
	input  strings.Builder // вход инструмента
	// citations — ссылки текста из citations_delta (chat-web); nil — их не было.
	citations []json.RawMessage
}

// streamData — поля всех известных событий потока.
type streamData struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		Model string          `json:"model"`
		Usage json.RawMessage `json:"usage"`
	} `json:"message"`
	ContentBlock map[string]json.RawMessage `json:"content_block"`
	Delta        struct {
		Type        string          `json:"type"`
		Text        string          `json:"text"`
		Citation    json.RawMessage `json:"citation"`
		Thinking    string          `json:"thinking"`
		Signature   string          `json:"signature"`
		PartialJSON string          `json:"partial_json"`
		StopReason  string          `json:"stop_reason"`
	} `json:"delta"`
	Usage json.RawMessage `json:"usage"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// readStream читает поток до message_stop; поток, кончившийся раньше, — обрыв.
func readStream(r io.Reader, onEvent func(StreamEvent)) (StreamReply, bool, error) {
	var (
		reply  StreamReply
		order  []int
		blocks = map[int]*streamBlock{}
	)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxResponseBytes)
	for sc.Scan() {
		// Вид события повторён внутри data, строки event и комментарии не нужны.
		payload, ok := bytes.CutPrefix(sc.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		var d streamData
		if err := json.Unmarshal(payload, &d); err != nil {
			return reply, true, fmt.Errorf("parse model stream: %w", err)
		}
		switch d.Type {
		case "message_start":
			reply.observeModel(d.Message.Model)
			if err := mergeUsage(&reply.Usage, &reply.Seen, d.Message.Usage); err != nil {
				return reply, true, err
			}
			publishUsage(r, reply)
		case "content_block_start":
			b := &streamBlock{fields: d.ContentBlock, kind: rawString(d.ContentBlock["type"])}
			if _, dup := blocks[d.Index]; !dup {
				order = append(order, d.Index)
			}
			blocks[d.Index] = b
			if b.kind == "tool_use" || b.kind == "server_tool_use" {
				onEvent(StreamEvent{Kind: StreamToolStart, Index: d.Index,
					ToolID: rawString(b.fields["id"]), ToolName: rawString(b.fields["name"])})
			}
		case "content_block_delta":
			b := blocks[d.Index]
			if b == nil {
				return reply, true, fmt.Errorf("model stream: delta for unknown block %d", d.Index)
			}
			switch d.Delta.Type {
			case "text_delta":
				b.text.WriteString(d.Delta.Text)
				onEvent(StreamEvent{Kind: StreamText, Index: d.Index, Text: d.Delta.Text})
			case "thinking_delta":
				b.text.WriteString(d.Delta.Thinking)
				onEvent(StreamEvent{Kind: StreamThinking, Index: d.Index, Text: d.Delta.Thinking})
			case "signature_delta":
				b.sign.WriteString(d.Delta.Signature)
			case "input_json_delta":
				b.input.WriteString(d.Delta.PartialJSON)
			case "citations_delta":
				if len(d.Delta.Citation) > 0 {
					b.citations = append(b.citations, d.Delta.Citation)
				}
			}
		case "message_delta":
			if d.Delta.StopReason != "" {
				reply.StopReason = d.Delta.StopReason
			}
			if err := mergeUsage(&reply.Usage, &reply.Seen, d.Usage); err != nil {
				return reply, true, err
			}
			publishUsage(r, reply)
		case "message_stop":
			content, err := joinBlocks(order, blocks, reply.StopReason)
			if err != nil {
				return reply, true, err
			}
			reply.Content = content
			return reply, false, nil
		case "error":
			retryable := d.Error.Type == "overloaded_error" || d.Error.Type == "api_error"
			return reply, retryable, &ModelError{Type: d.Error.Type, Message: d.Error.Message}
		}
	}
	if err := sc.Err(); err != nil {
		return reply, true, fmt.Errorf("read model stream: %w", err)
	}
	return reply, true, errors.New("model stream ended before the reply was complete")
}

// mergeUsage накладывает присланные поля поверх известных: message_delta сильнее message_start.
// Presence полей фиксируется в seen: отсутствие поля и явный ноль различимы.
func mergeUsage(u *StreamUsage, seen *UsageSeen, raw json.RawMessage) error {
	if len(raw) == 0 {
		return nil
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) == nil {
		if val, ok := keys["input_tokens"]; ok && string(val) != "null" {
			seen.Input = true
		}
		if val, ok := keys["cache_read_input_tokens"]; ok && string(val) != "null" {
			seen.CacheRead = true
		}
		if val, ok := keys["cache_creation_input_tokens"]; ok && string(val) != "null" {
			seen.CacheCreation = true
		}
		if val, ok := keys["output_tokens"]; ok && string(val) != "null" {
			seen.Output = true
		}
	}
	if err := json.Unmarshal(raw, u); err != nil {
		return fmt.Errorf("parse model usage: %w", err)
	}
	return nil
}

// joinBlocks собирает блоки в content; незаконченный вызов при max_tokens отбрасывается.
func joinBlocks(order []int, blocks map[int]*streamBlock, stop string) (json.RawMessage, error) {
	out := make([]map[string]json.RawMessage, 0, len(order))
	for _, i := range order {
		b := blocks[i]
		switch b.kind {
		case "text":
			b.fields["text"] = jsonString(rawString(b.fields["text"]) + b.text.String())
			if err := joinCitations(b); err != nil {
				return nil, err
			}
		case "thinking":
			b.fields["thinking"] = jsonString(rawString(b.fields["thinking"]) + b.text.String())
			b.fields["signature"] = jsonString(rawString(b.fields["signature"]) + b.sign.String())
		case "tool_use", "server_tool_use":
			cut := stop == "max_tokens"
			if b.input.Len() == 0 && cut {
				continue
			}
			if b.input.Len() > 0 {
				if !json.Valid([]byte(b.input.String())) {
					if cut {
						continue
					}
					return nil, fmt.Errorf("model returned unparsable input of tool %s", rawString(b.fields["name"]))
				}
				b.fields["input"] = json.RawMessage(b.input.String())
			}
		}
		out = append(out, b.fields)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("build model reply: %w", err)
	}
	return raw, nil
}

// joinCitations добавляет ссылки из дельт к ссылкам content_block_start; пустой
// массив без дельт не пишется: стенд и формат openai его не ждут.
func joinCitations(b *streamBlock) error {
	var list []json.RawMessage
	if raw, ok := b.fields["citations"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &list); err != nil {
			return fmt.Errorf("parse model citations: %w", err)
		}
	}
	list = append(list, b.citations...)
	if len(list) == 0 {
		delete(b.fields, "citations")
		return nil
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return fmt.Errorf("build model citations: %w", err)
	}
	b.fields["citations"] = raw
	return nil
}

// rawString — строка из JSON; не строка или отсутствие — пусто.
func rawString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

func jsonString(s string) json.RawMessage { return stringContent(s) }

type usageReader struct {
	io.Reader
	note func(StreamAttempt)
}

func publishUsage(r io.Reader, reply StreamReply) {
	if ur, ok := r.(usageReader); ok {
		ur.note(StreamAttempt{Sent: true, Progress: true, Usage: reply.Usage, Seen: reply.Seen})
	}
}

// Расход читается независимо от содержимого ответа, в том числе при отказе API.
func noteBody(data []byte, note func(StreamAttempt)) {
	if reply, ok := bodyUsage(data); ok {
		note(StreamAttempt{Sent: true, Progress: true, Usage: reply.Usage, Seen: reply.Seen})
	}
}

// bodyUsage — usage из тела ответа целиком, независимо от его содержимого.
func bodyUsage(data []byte) (StreamReply, bool) {
	var raw struct{ Usage json.RawMessage }
	if json.Unmarshal(data, &raw) != nil || len(raw.Usage) == 0 {
		return StreamReply{}, false
	}
	var reply StreamReply
	if err := mergeUsage(&reply.Usage, &reply.Seen, raw.Usage); err != nil {
		return StreamReply{}, false
	}
	var chunk oaiStreamChunk
	if json.Unmarshal(data, &chunk) == nil {
		applyOpenAIUsage(&reply, chunk)
	}
	return reply, true
}

// Запись запроса подтверждает отправку даже при обрыве до заголовков.
// Для транспорта без трассировки подтверждением служит полученный ответ.
func sendObserved(client *http.Client, req *http.Request, note func(StreamAttempt)) (*http.Response, error) {
	if note == nil {
		return client.Do(req)
	}
	note(StreamAttempt{Start: true})
	return sendPlanned(client, req, note)
}
func sendPlanned(client *http.Client, req *http.Request, note func(StreamAttempt)) (*http.Response, error) {
	if note == nil {
		return client.Do(req)
	}
	if err := req.Context().Err(); err != nil {
		note(StreamAttempt{Err: err})
		return nil, err
	}
	var once sync.Once
	sent := false
	confirm := func() { sent = true; note(StreamAttempt{Sent: true, Progress: true}) }
	trace := &httptrace.ClientTrace{WroteRequest: func(info httptrace.WroteRequestInfo) {
		if info.Err == nil {
			once.Do(confirm)
		}
	}}
	resp, err := client.Do(req.WithContext(httptrace.WithClientTrace(req.Context(), trace)))
	once.Do(func() {
		if resp != nil {
			confirm()
		}
	})
	if err != nil {
		note(StreamAttempt{Sent: sent, Uncertain: !sent, Err: err})
	}
	return resp, err
}

// Несовместимые идентификаторы в одном потоке не подтверждают модель.
func (r *StreamReply) observeModel(id string) {
	if id == "" {
		return
	}
	if r.Model != "" && r.Model != id {
		r.Model = ""
		r.modelConflict = true
	}
	if !r.modelConflict {
		r.Model = id
	}
}
