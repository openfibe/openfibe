package native_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/secrets"
)

// Сценарии профиля kind: api в исполнителе (advisory-reviewers, specs/native-executor).

// advAPIProfile — профиль api сервиса srv с форматом format и полосой lane.
func advAPIProfile(srv *httptest.Server, format string, lane config.Lane) config.Profile {
	return config.Profile{
		Name: "glm", Kind: config.KindAPI, BaseURL: srv.URL, Model: "m",
		Lane: lane, Format: format,
	}
}

// advAPIReq — запрос только для чтения в рабочей копии t.TempDir().
func advAPIReq(t *testing.T, p config.Profile, mode executor.Mode) executor.ExecRequest {
	t.Helper()
	return executor.ExecRequest{
		WorkDir: t.TempDir(),
		Prompt:  "review the patch",
		Mode:    mode,
		Timeout: 30 * time.Second,
		Profile: p,
	}
}

// advAPIStore — хранилище ключей с сохранённым ключом адреса srv.
func advAPIStore(t *testing.T, srv *httptest.Server, key string) secrets.File {
	t.Helper()
	origin, err := config.Origin(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	f := secrets.File{Path: filepath.Join(t.TempDir(), "keys.yaml")}
	if err := f.Set(t.Context(), origin, key); err != nil {
		t.Fatal(err)
	}
	return f
}

// advAPIEx — исполнитель с ключами store и короткими повторами.
func advAPIEx(store secrets.KeyGetter) *native.Executor {
	return native.New(native.Options{Keys: store, RetryDelays: []time.Duration{time.Millisecond, time.Millisecond}})
}

// advSSE — тело ответа SSE из строк data.
func advSSE(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("data: " + l + "\n\n")
	}
	return b.String()
}

// advOAIToolCall — поток openai с одним вызовом инструмента.
func advOAIToolCall(id, name, args string) string {
	chunk := map[string]any{"choices": []any{map[string]any{
		"index": 0,
		"delta": map[string]any{"tool_calls": []any{map[string]any{
			"index": 0, "id": id, "type": "function",
			"function": map[string]any{"name": name, "arguments": args},
		}}},
		"finish_reason": "tool_calls",
	}}}
	raw, _ := json.Marshal(chunk)
	return advSSE(string(raw), "[DONE]")
}

// advOAIText — поток openai с текстовым ответом.
func advOAIText(text string) string {
	chunk := map[string]any{"choices": []any{map[string]any{
		"index":         0,
		"delta":         map[string]any{"content": text},
		"finish_reason": "stop",
	}}}
	raw, _ := json.Marshal(chunk)
	return advSSE(string(raw), "[DONE]")
}

// advAnthroToolCall — поток anthropic с одним вызовом инструмента.
func advAnthroToolCall(id, name, partialJSON string) string {
	return advSSE(
		`{"type":"message_start","message":{"usage":{"input_tokens":5,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"`+id+`","name":"`+name+`","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":`+jsonQuote(partialJSON)+`}}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
	)
}

// advAnthroText — поток anthropic с текстовым ответом.
func advAnthroText(text string) string {
	return advSSE(
		`{"type":"message_start","message":{"usage":{"input_tokens":5,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":`+jsonQuote(text)+`}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`,
	)
}

func jsonQuote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

// advRecord — сервер, записывающий тела запросов и выдающий ответы по списку.
type advRecord struct {
	mu     sync.Mutex
	bodies []string
	heads  []string
}

func (r *advRecord) handler(t *testing.T, replies ...func(w http.ResponseWriter, req *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.bodies = append(r.bodies, string(body))
		r.heads = append(r.heads, req.Header.Get("Authorization"))
		r.mu.Unlock()
		i := len(r.bodies) - 1
		if i < len(replies) {
			replies[i](w, req)
		} else {
			t.Errorf("запросов больше, чем ответов: %d", len(r.bodies))
			w.WriteHeader(500)
		}
	}
}

func (r *advRecord) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.bodies)
}

const advSchema = `{"type":"object","properties":{"verdict":{"type":"string"},"summary":{"type":"string"}},"required":["verdict","summary"]}`

// Сценарий «Чтение файла в формате openai»: сервис получает два запроса с ключом,
// второй — с содержимым файла; результат содержит ответ по схеме.
func TestAPIProfileOpenAIReadFile(t *testing.T) {
	const key = "sk-adv-openai"
	var rec advRecord
	srv := httptest.NewServer(rec.handler(t,
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, advOAIToolCall("call_1", "read_file", `{"path":"note.txt"}`))
		},
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, advOAIToolCall("call_2", "structured_output", `{"verdict":"approve","summary":"fine"}`))
		},
	))
	defer srv.Close()

	req := advAPIReq(t, advAPIProfile(srv, config.FormatOpenAI, config.LanePaid), executor.ModeReadOnly)
	if err := os.WriteFile(filepath.Join(req.WorkDir, "note.txt"), []byte("adv-openai-marker\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	req.JSONSchema = advSchema
	res, err := advAPIEx(advAPIStore(t, srv, key)).Run(t.Context(), req)
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if res.IsError {
		t.Fatalf("итог — сбой: %s", res.ResultText)
	}
	if rec.count() != 2 {
		t.Fatalf("запросов %d, ожидалось 2", rec.count())
	}
	for i, h := range rec.heads {
		if h != "Bearer "+key {
			t.Fatalf("заголовок %d-го запроса %q, ожидался Bearer %s", i+1, h, key)
		}
	}
	if !strings.Contains(rec.bodies[1], "adv-openai-marker") {
		t.Fatalf("второй запрос не содержит содержимого файла: %s", rec.bodies[1])
	}
	var got struct {
		Verdict string `json:"verdict"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal(res.StructuredOutput, &got); err != nil {
		t.Fatalf("StructuredOutput: %v (%s)", err, res.StructuredOutput)
	}
	if got.Verdict != "approve" || got.Summary != "fine" {
		t.Fatalf("ответ по схеме: %+v", got)
	}
}

// Тот же сценарий в формате anthropic.
func TestAPIProfileAnthropicReadFile(t *testing.T) {
	const key = "sk-adv-anthro"
	var rec advRecord
	srv := httptest.NewServer(rec.handler(t,
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, advAnthroToolCall("tu_1", "read_file", `{"path":"note.txt"}`))
		},
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, advAnthroToolCall("tu_2", "structured_output", `{"verdict":"concerns","summary":"hmm"}`))
		},
	))
	defer srv.Close()

	req := advAPIReq(t, advAPIProfile(srv, config.FormatAnthropic, config.LanePaid), executor.ModeReadOnly)
	if err := os.WriteFile(filepath.Join(req.WorkDir, "note.txt"), []byte("adv-anthro-marker\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	req.JSONSchema = advSchema
	res, err := advAPIEx(advAPIStore(t, srv, key)).Run(t.Context(), req)
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if res.IsError {
		t.Fatalf("итог — сбой: %s", res.ResultText)
	}
	if rec.count() != 2 {
		t.Fatalf("запросов %d, ожидалось 2", rec.count())
	}
	if !strings.Contains(rec.bodies[1], "adv-anthro-marker") {
		t.Fatalf("второй запрос не содержит содержимого файла: %s", rec.bodies[1])
	}
	var got struct{ Verdict string }
	if err := json.Unmarshal(res.StructuredOutput, &got); err != nil || got.Verdict != "concerns" {
		t.Fatalf("StructuredOutput: %v (%s)", err, res.StructuredOutput)
	}
}

// Сценарий «Ключа нет»: платный профиль без ключа — сбой с причиной об адресе,
// сервис запросов не получает.
func TestAPIProfileNoKey(t *testing.T) {
	var rec advRecord
	srv := httptest.NewServer(rec.handler(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	res, err := advAPIEx(secrets.File{Path: filepath.Join(t.TempDir(), "keys.yaml")}).
		Run(t.Context(), advAPIReq(t, advAPIProfile(srv, config.FormatOpenAI, config.LanePaid), executor.ModeReadOnly))
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if !res.IsError {
		t.Fatalf("итог не сбой: %+v", res)
	}
	if !strings.Contains(res.ResultText, srv.URL) || !strings.Contains(res.ResultText, "no API key is saved for") {
		t.Fatalf("причина без адреса сервиса: %q", res.ResultText)
	}
	if rec.count() != 0 {
		t.Fatalf("запросов к сервису %d", rec.count())
	}
}

// Сценарий «Отказ сервиса»: 401 — сбой с этим кодом; ключ в тексты и транскрипт не входит,
// даже если сервис повторил его в теле отказа.
func TestAPIProfileServiceRefusal(t *testing.T) {
	const key = "sk-adv-leak-check"
	var rec advRecord
	srv := httptest.NewServer(rec.handler(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(401)
		_, _ = io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"bad token `+key+`"}}`)
	}))
	defer srv.Close()

	res, err := advAPIEx(advAPIStore(t, srv, key)).
		Run(t.Context(), advAPIReq(t, advAPIProfile(srv, config.FormatOpenAI, config.LanePaid), executor.ModeReadOnly))
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if !res.IsError {
		t.Fatalf("итог не сбой: %+v", res)
	}
	if !strings.Contains(res.ResultText, "401") {
		t.Fatalf("причина без кода отказа: %q", res.ResultText)
	}
	for name, data := range map[string]string{
		"ResultText": res.ResultText,
		"RawOutput":  string(res.RawOutput),
		"FullOutput": string(res.FullOutput),
	} {
		if strings.Contains(data, key) {
			t.Fatalf("%s содержит ключ: %s", name, data)
		}
	}
	if rec.count() != 1 {
		t.Fatalf("401 не повторяется: запросов %d", rec.count())
	}
}

// Сценарий «Файл секретов»: read_file для .env отвергается, содержимое файлу сервису не уходит.
func TestAPIProfileSecretFile(t *testing.T) {
	const marker = "adv-secret-marker"
	var rec advRecord
	srv := httptest.NewServer(rec.handler(t,
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, advOAIToolCall("call_1", "read_file", `{"path":".env"}`))
		},
		func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, advOAIText("done"))
		},
	))
	defer srv.Close()

	req := advAPIReq(t, advAPIProfile(srv, config.FormatOpenAI, config.LaneFree), executor.ModeReadOnly)
	if err := os.WriteFile(filepath.Join(req.WorkDir, ".env"), []byte(marker+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := advAPIEx(nil).Run(t.Context(), req)
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if res.IsError || res.ResultText != "done" {
		t.Fatalf("итог: %+v %q", res.IsError, res.ResultText)
	}
	for i, body := range rec.bodies {
		if strings.Contains(body, marker) {
			t.Fatalf("%d-й запрос содержит содержимое .env", i+1)
		}
	}
}

// Бесплатный профиль без ключа идёт без ключа: заголовка Authorization нет.
func TestAPIProfileFreeNoKey(t *testing.T) {
	var rec advRecord
	srv := httptest.NewServer(rec.handler(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, advOAIText("hello"))
	}))
	defer srv.Close()

	res, err := advAPIEx(nil).Run(t.Context(), advAPIReq(t, advAPIProfile(srv, config.FormatOpenAI, config.LaneFree), executor.ModeReadOnly))
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if res.IsError || res.ResultText != "hello" {
		t.Fatalf("итог: %+v %q", res.IsError, res.ResultText)
	}
	if rec.count() != 1 || rec.heads[0] != "" {
		t.Fatalf("заголовков %v, запросов %d", rec.heads, rec.count())
	}
}

// Сценарий «Профиль API пишет код»: kind api в режимах implement и test_only —
// ошибка Run до сети.
func TestAPIProfileWriteModeRefused(t *testing.T) {
	var rec advRecord
	srv := httptest.NewServer(rec.handler(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
	}))
	defer srv.Close()

	ex := advAPIEx(advAPIStore(t, srv, "sk-adv-mode"))
	for _, mode := range []executor.Mode{executor.ModeImplement, executor.ModeTestOnly} {
		if _, err := ex.Run(t.Context(), advAPIReq(t, advAPIProfile(srv, config.FormatOpenAI, config.LanePaid), mode)); err == nil {
			t.Fatalf("режим %s: ожидалась ошибка", mode)
		}
	}
	if rec.count() != 0 {
		t.Fatalf("запросов к сервису %d", rec.count())
	}
}

// Ключ, который модель повторила в ответе по схеме, вырезается и там.
func TestAPIProfileKeyCutFromStructuredOutput(t *testing.T) {
	const key = "sk-adv-structured"
	var rec advRecord
	srv := httptest.NewServer(rec.handler(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, advOAIToolCall("c", "structured_output", `{"verdict":"approve","summary":"found `+key+`"}`))
	}))
	defer srv.Close()
	req := advAPIReq(t, advAPIProfile(srv, config.FormatOpenAI, config.LanePaid), executor.ModeReadOnly)
	req.JSONSchema = advSchema
	res, err := advAPIEx(advAPIStore(t, srv, key)).Run(t.Context(), req)
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	if s := string(res.StructuredOutput); strings.Contains(s, key) || !strings.Contains(s, "found [redacted]") {
		t.Fatalf("StructuredOutput: %s", s)
	}
}

func TestIsolatedReviewHasNoTools(t *testing.T) {
	for _, attemptTool := range []bool{false, true} {
		var rec advRecord
		srv := httptest.NewServer(rec.handler(t, func(w http.ResponseWriter, _ *http.Request) {
			raw := advOAIText(`{"verdict":"approve"}`)
			if attemptTool {
				raw = advOAIToolCall("call_1", "read_file", `{"path":"file"}`)
			}
			_, _ = io.WriteString(w, strings.ReplaceAll(raw, `{"choices":`, `{"model":"m","choices":`))
		}))
		req := advAPIReq(t, advAPIProfile(srv, config.FormatOpenAI, config.LanePaid), executor.ModeReadOnly)
		req.IsolatedReview, req.RequireModel = true, true
		req.JSONSchema = advSchema
		res, err := advAPIEx(advAPIStore(t, srv, "sk-test")).Run(t.Context(), req)
		srv.Close()
		if err != nil || rec.count() != 1 || strings.Contains(rec.bodies[0], "read_file") || res.IsError != attemptTool || !attemptTool && string(res.StructuredOutput) != `{"verdict":"approve"}` {
			t.Fatal(res, err, rec.bodies)
		}
	}
}
