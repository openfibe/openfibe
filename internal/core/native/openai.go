package native

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Формат openai (Chat Completions) для диалога (chat-any-model, design §3):
// история хранится блоками Anthropic, перевод — на каждом запросе.

const formatOpenAI = "openai"

// officialAnthropic — API Anthropic: принимает ключ только в x-api-key.
const officialAnthropic = "api.anthropic.com"

// setAPIHeaders ставит заголовки формата и ключа (design §3).
func setAPIHeaders(h http.Header, baseURL, format, key string) {
	if format == formatOpenAI {
		if key != "" {
			h.Set("Authorization", "Bearer "+key)
		}
		return
	}
	h.Set("anthropic-version", anthropicVersion)
	if key == "" {
		h.Set("x-api-key", "local")
		return
	}
	h.Set("x-api-key", key)
	if u, err := url.Parse(baseURL); err != nil || !strings.EqualFold(u.Hostname(), officialAnthropic) {
		h.Set("Authorization", "Bearer "+key)
	}
}

// errForeignRedirect — перенаправление на другой адрес; повтор не поможет.
var errForeignRedirect = errors.New("redirect refused")

// keyedClient — клиент для запроса с ключом: по перенаправлению на другой адрес
// (схема, хост, порт) он не идёт. Go снимает при этом только Authorization,
// а x-api-key пересылает, и Authorization — тоже, если хост тот же.
func keyedClient(c *http.Client, key string) *http.Client {
	if key == "" {
		return c
	}
	cc := *c
	next := c.CheckRedirect
	cc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if origin(req.URL) != origin(via[0].URL) {
			return fmt.Errorf("%w: the service redirected to %s, the API key is sent only to %s", errForeignRedirect, origin(req.URL), origin(via[0].URL))
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &cc
}

// origin — схема, хост и порт адреса; порт по умолчанию подставляется.
func origin(u *url.URL) string {
	scheme, port := strings.ToLower(u.Scheme), u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[scheme]
	}
	return scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// oaiMessage — сообщение Chat Completions.
type oaiMessage struct {
	Role       string        `json:"role"`
	Content    any           `json:"content,omitempty"` // *string или []oaiPart
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

type oaiToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaiTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

// anthBlock — блок Anthropic в истории.
type anthBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	Source    *struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	} `json:"source"`
}

// oaiPart — часть сообщения Chat Completions: текст или картинка (chat-images).
type oaiPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL *struct {
		URL string `json:"url"`
	} `json:"image_url,omitempty"`
}

// imagePart — часть image_url из блока картинки base64; ok=false — не картинка.
func imagePart(b anthBlock) (oaiPart, bool) {
	if b.Type != "image" || b.Source == nil || b.Source.Type != "base64" {
		return oaiPart{}, false
	}
	p := oaiPart{Type: "image_url", ImageURL: &struct {
		URL string `json:"url"`
	}{URL: "data:" + b.Source.MediaType + ";base64," + b.Source.Data}}
	return p, true
}

// blocksOf разбирает content: строку или массив блоков.
func blocksOf(content json.RawMessage) ([]anthBlock, error) {
	var s string
	if json.Unmarshal(content, &s) == nil {
		return []anthBlock{{Type: "text", Text: s}}, nil
	}
	var out []anthBlock
	if err := json.Unmarshal(content, &out); err != nil {
		return nil, fmt.Errorf("read dialogue message: %w", err)
	}
	return out, nil
}

// resultText — текст результата инструмента: строка или текстовые блоки.
func resultText(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	bs, err := blocksOf(content)
	if err != nil {
		return string(content)
	}
	var parts []string
	for _, b := range bs {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func strPtr(s string) *string { return &s }

// toOpenAI переводит историю: результаты инструментов — сообщения tool перед
// текстом пользователя, рассуждения отбрасываются.
func toOpenAI(system string, msgs []Message) ([]oaiMessage, error) {
	var out []oaiMessage
	if system != "" {
		out = append(out, oaiMessage{Role: "system", Content: strPtr(system)})
	}
	for _, m := range msgs {
		bs, err := blocksOf(m.Content)
		if err != nil {
			return nil, err
		}
		var texts []string
		if m.Role == "assistant" {
			msg := oaiMessage{Role: "assistant"}
			for _, b := range bs {
				switch b.Type {
				case "text":
					texts = append(texts, b.Text)
				case "tool_use":
					tc := oaiToolCall{ID: b.ID, Type: "function"}
					tc.Function.Name = b.Name
					tc.Function.Arguments = "{}"
					if len(b.Input) > 0 {
						tc.Function.Arguments = string(b.Input)
					}
					msg.ToolCalls = append(msg.ToolCalls, tc)
				}
			}
			if len(texts) > 0 {
				msg.Content = strPtr(strings.Join(texts, "\n"))
			}
			if msg.Content == nil && len(msg.ToolCalls) == 0 {
				msg.Content = strPtr("")
			}
			out = append(out, msg)
			continue
		}
		// Картинки идут частями; сообщение без картинок остаётся строкой.
		var parts, resultImages []oaiPart
		hasImage := false
		for _, b := range bs {
			switch b.Type {
			case "tool_result":
				out = append(out, oaiMessage{Role: "tool", ToolCallID: b.ToolUseID, Content: strPtr(resultText(b.Content))})
				// Chat Completions не принимает картинки в сообщении tool.
				if inner, err := blocksOf(b.Content); err == nil {
					for _, ib := range inner {
						if p, ok := imagePart(ib); ok {
							resultImages = append(resultImages, p)
						}
					}
				}
			case "text":
				texts = append(texts, b.Text)
				parts = append(parts, oaiPart{Type: "text", Text: b.Text})
			case "image":
				if p, ok := imagePart(b); ok {
					parts, hasImage = append(parts, p), true
				}
			}
		}
		if len(resultImages) > 0 {
			out = append(out, oaiMessage{Role: "user", Content: append([]oaiPart{{Type: "text", Text: "Images from tool results:"}}, resultImages...)})
		}
		switch {
		case hasImage:
			out = append(out, oaiMessage{Role: m.Role, Content: parts})
		case len(texts) > 0:
			out = append(out, oaiMessage{Role: m.Role, Content: strPtr(strings.Join(texts, "\n"))})
		}
	}
	return out, nil
}

// openAIBody — тело запроса Chat Completions.
func openAIBody(req StreamRequest) ([]byte, error) {
	msgs, err := toOpenAI(req.System, req.Messages)
	if err != nil {
		return nil, fmt.Errorf("build model request: %w", err)
	}
	var toolList []oaiTool
	for _, sp := range req.Tools {
		var t oaiTool
		t.Type = "function"
		t.Function.Name, t.Function.Description, t.Function.Parameters = sp.Name, sp.Description, sp.InputSchema
		toolList = append(toolList, t)
	}
	body, err := json.Marshal(struct {
		Model               string       `json:"model"`
		Effort              string       `json:"reasoning_effort,omitempty"`
		Messages            []oaiMessage `json:"messages"`
		Tools               []oaiTool    `json:"tools,omitempty"`
		MaxCompletionTokens int          `json:"max_completion_tokens,omitempty"`
		Stream              bool         `json:"stream"`
		StreamOptions       struct {
			IncludeUsage bool `json:"include_usage"`
		} `json:"stream_options"`
	}{Effort: req.Effort, Model: req.Model, Messages: msgs, Tools: toolList, MaxCompletionTokens: req.MaxTokens, Stream: true,
		StreamOptions: struct {
			IncludeUsage bool `json:"include_usage"`
		}{true}})
	if err != nil {
		return nil, fmt.Errorf("build model request: %w", err)
	}
	return body, nil
}

// oaiStreamChunk — кусок потока Chat Completions.
type oaiStreamChunk struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        *int `json:"prompt_tokens"`
		CompletionTokens    *int `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens *int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// oaiCall — собираемый вызов инструмента.
type oaiCall struct {
	index int // номер блока в событиях
	id    string
	name  string
	args  strings.Builder
}

// readOpenAIStream собирает поток в блоки Anthropic: рассуждения, текст, вызовы.
// Номера блоков в событиях — по порядку появления.
func readOpenAIStream(r io.Reader, onEvent func(StreamEvent)) (StreamReply, bool, error) {
	var (
		reply             StreamReply
		thinking, text    strings.Builder
		thinkIdx, textIdx = -1, -1
		next              int
		calls             []*oaiCall
		byIndex           = map[int]*oaiCall{}
		finish            string
	)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxResponseBytes)
	done := false
	for sc.Scan() {
		payload, ok := bytes.CutPrefix(sc.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		payload = bytes.TrimSpace(payload)
		if string(payload) == "[DONE]" {
			done = true
			break
		}
		var ch oaiStreamChunk
		if err := json.Unmarshal(payload, &ch); err != nil {
			return reply, true, fmt.Errorf("parse model stream: %w", err)
		}
		reply.observeModel(ch.Model)
		if ch.Usage != nil {
			applyOpenAIUsage(&reply, ch)
			publishUsage(r, reply)
		}
		if ch.Error != nil {
			retryable := ch.Error.Type == "server_error" || ch.Error.Type == "overloaded_error"
			return reply, retryable, &ModelError{Type: ch.Error.Type, Message: ch.Error.Message}
		}
		for _, c := range ch.Choices {
			d := c.Delta
			if s := d.ReasoningContent + d.Reasoning; s != "" {
				if thinkIdx < 0 {
					thinkIdx, next = next, next+1
				}
				thinking.WriteString(s)
				onEvent(StreamEvent{Kind: StreamThinking, Index: thinkIdx, Text: s})
			}
			if d.Content != "" {
				if textIdx < 0 {
					textIdx, next = next, next+1
				}
				text.WriteString(d.Content)
				onEvent(StreamEvent{Kind: StreamText, Index: textIdx, Text: d.Content})
			}
			for _, tc := range d.ToolCalls {
				call := byIndex[tc.Index]
				if call == nil {
					call = &oaiCall{index: next}
					next++
					byIndex[tc.Index] = call
					calls = append(calls, call)
				}
				if tc.ID != "" && call.id == "" {
					call.id = tc.ID
				}
				if tc.Function.Name != "" && call.name == "" {
					call.name = tc.Function.Name
					if call.id == "" {
						call.id = fmt.Sprintf("call_%d", call.index)
					}
					onEvent(StreamEvent{Kind: StreamToolStart, Index: call.index, ToolID: call.id, ToolName: call.name})
				}
				call.args.WriteString(tc.Function.Arguments)
			}
			if c.FinishReason != nil && *c.FinishReason != "" {
				finish = *c.FinishReason
			}
		}
	}
	if err := sc.Err(); err != nil {
		return reply, true, fmt.Errorf("read model stream: %w", err)
	}
	if finish == "" {
		if done {
			return reply, true, errors.New("model stream ended without a finish reason")
		}
		return reply, true, errors.New("model stream ended before the reply was complete")
	}
	switch {
	case finish == "tool_calls" || len(calls) > 0 && finish == "stop":
		reply.StopReason = "tool_use"
	case finish == "length":
		reply.StopReason = "max_tokens"
	case finish == "stop":
		reply.StopReason = "end_turn"
	default:
		reply.StopReason = finish
	}
	var out []map[string]any
	if thinkIdx >= 0 {
		// Метка формата: такой блок не уходит ни в один запрос (chat-any-model, решение 10).
		out = append(out, map[string]any{"type": "thinking", "thinking": thinking.String(), "signature": "", "format": formatOpenAI})
	}
	if textIdx >= 0 {
		out = append(out, map[string]any{"type": "text", "text": text.String()})
	}
	for _, c := range calls {
		args := strings.TrimSpace(c.args.String())
		if args == "" {
			args = "{}"
		}
		if !json.Valid([]byte(args)) {
			if reply.StopReason == "max_tokens" {
				continue
			}
			return reply, false, fmt.Errorf("model returned unparsable input of tool %s", c.name)
		}
		out = append(out, map[string]any{"type": "tool_use", "id": c.id, "name": c.name, "input": json.RawMessage(args)})
	}
	if out == nil {
		out = []map[string]any{}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return reply, false, fmt.Errorf("build model reply: %w", err)
	}
	reply.Content = raw
	return reply, false, nil
}

// ListModels — модели сервиса по ключу (design §3): GET <base>/v1/models у
// anthropic, <base>/models у openai. Платного вызова нет; ключ в текст ошибки не идёт.
// У OpenCode Go список берётся полный (opencode-go, design §6).
func ListModels(ctx context.Context, client *http.Client, baseURL, format, key string) (_ []ServiceModel, err error) {
	defer func() { err = hideKey(err, key) }()
	if client == nil {
		client = http.DefaultClient
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if u, err := url.Parse(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("list models: the service address is not an http or https URL")
	}
	endpoint := base + "/v1/models"
	if format == formatOpenAI {
		endpoint = base + "/models"
	}
	goPlan := isOpenCodeGo(base)
	if goPlan {
		endpoint = openCodeGoURL + "v1/models"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	setAPIHeaders(req.Header, base, format, key)
	resp, err := keyedClient(client, key).Do(req)
	if err != nil {
		return nil, fmt.Errorf("list models: the service %s is unavailable: %w", base, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("list models: read the answer of %s: %w", base, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list models: the service %s returned %v", base, statusError(resp.StatusCode, data, key))
	}
	var body struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, fmt.Errorf("list models: parse the answer of %s: %w", base, err)
	}
	var out []ServiceModel
	for _, raw := range body.Data {
		// Поле чужого типа не должно отнять весь список: остальные поля разбираются.
		var m listedModel
		_ = json.Unmarshal(raw, &m)
		id := strings.TrimSpace(m.ID)
		// Вид модели значит «ведёт диалог» только у OpenCode: у Anthropic там всегда model.
		if id == "" || (goPlan && m.Type != "" && m.Type != "chat") {
			continue
		}
		out = append(out, ServiceModel{ID: id, Name: cmp.Or(m.DisplayName, m.Name, id), Family: config.FamilyOf(id), ContextWindow: m.window()})
	}
	return out, nil
}

// ServiceModel — модель из списка сервиса.
type ServiceModel struct {
	ID            string
	Name          string // название для людей; без него — ID
	Family        string // config.FamilyOf
	ContextWindow int    // 0 — сервис не сообщил
}

// listedModel — запись списка моделей; окно у каждого сервиса в своём поле.
type listedModel struct {
	ID             string `json:"id"`
	Type           string `json:"type"`
	DisplayName    string `json:"display_name"`
	Name           string `json:"name"`
	ContextLength  int    `json:"context_length"`   // OpenRouter
	MaxInputTokens int    `json:"max_input_tokens"` // Anthropic
	ContextWindow  int    `json:"context_window"`
	MaxModelLen    int    `json:"max_model_len"` // vLLM
	Limit          struct {
		Context int `json:"context"`
		Input   int `json:"input"`
	} `json:"limit"` // OpenCode
	Meta struct {
		NCtx int `json:"n_ctx"`
	} `json:"meta"` // llama.cpp
}

func (m listedModel) window() int {
	limit := m.Limit.Context
	if m.Limit.Input > 0 && (limit <= 0 || m.Limit.Input < limit) {
		limit = m.Limit.Input
	}
	for _, n := range []int{limit, m.ContextLength, m.MaxInputTokens, m.ContextWindow, m.MaxModelLen, m.Meta.NCtx} {
		if n > 0 {
			return n
		}
	}
	return 0
}

func applyOpenAIUsage(reply *StreamReply, ch oaiStreamChunk) {
	u := ch.Usage
	if u == nil {
		return
	}
	total := reply.Usage.InputTokens + reply.Usage.CacheReadInputTokens
	if v := u.PromptTokens; v != nil {
		reply.Seen.Input = true
		total = *v
	}
	if v := u.PromptTokensDetails.CachedTokens; v != nil {
		reply.Seen.CacheRead = true
		reply.Usage.CacheReadInputTokens = *v
	}
	reply.Usage.InputTokens = max(0, total-reply.Usage.CacheReadInputTokens)
	if v := u.CompletionTokens; v != nil {
		reply.Seen.Output = true
		reply.Usage.OutputTokens = *v
	}
}
