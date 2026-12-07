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
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// fakeReply — заготовленный ответ сервера модели.
type fakeReply struct {
	status int    // 0 — 200
	body   string // тело ответа
	hang   bool   // не отвечать, пока клиент не уйдёт
}

// fakeModel — сервер Messages API с заготовленными ответами; последний ответ повторяется.
type fakeModel struct {
	mu      sync.Mutex
	replies []fakeReply
	reqs    []map[string]any
	paths   []string
	headers []http.Header
}

func newFakeModel(t *testing.T, replies ...fakeReply) (*fakeModel, *httptest.Server) {
	t.Helper()
	f := &fakeModel{replies: replies}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeModel) serve(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(data, &body)
	f.mu.Lock()
	idx := len(f.reqs)
	f.reqs = append(f.reqs, body)
	f.paths = append(f.paths, r.URL.Path)
	f.headers = append(f.headers, r.Header.Clone())
	rep := f.replies[len(f.replies)-1]
	if idx < len(f.replies) {
		rep = f.replies[idx]
	}
	f.mu.Unlock()
	if rep.hang {
		<-r.Context().Done()
		return
	}
	status := rep.status
	if status == 0 {
		status = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, rep.body)
}

func (f *fakeModel) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func (f *fakeModel) req(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[i]
}

func fakeOK(body string) fakeReply { return fakeReply{body: body} }

func fakeToolUse(id, name, input string) string {
	return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":%s}`, id, name, input)
}

func fakeText(s string) string { return fmt.Sprintf(`{"type":"text","text":%q}`, s) }

const fakeThinking = `{"type":"thinking","thinking":"думаю","signature":""}`

func fakeMessage(stop, usage string, blocks ...string) string {
	if usage == "" {
		usage = `{"input_tokens":1,"output_tokens":1}`
	}
	return fmt.Sprintf(`{"id":"msg","type":"message","role":"assistant","model":"m","content":[%s],"stop_reason":%q,"usage":%s}`,
		strings.Join(blocks, ","), stop, usage)
}

func testProfile(srv *httptest.Server) config.Profile {
	return config.Profile{
		Name:    "basalt",
		Kind:    config.KindLocalStand,
		Family:  "qwen",
		Lane:    config.LaneFree,
		BaseURL: srv.URL + "/",
		Model:   "test-model",
	}
}

func testExecutor() *Executor {
	return New(Options{RetryDelays: []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}})
}

func testRequest(t *testing.T, srv *httptest.Server) executor.ExecRequest {
	t.Helper()
	return executor.ExecRequest{
		WorkDir: t.TempDir(),
		Prompt:  "task-prompt-xyz",
		Profile: testProfile(srv),
		Mode:    executor.ModeImplement,
		Timeout: 30 * time.Second,
	}
}

// messages возвращает поле messages запроса.
func reqMessages(t *testing.T, body map[string]any) []any {
	t.Helper()
	msgs, okCast := body["messages"].([]any)
	if !okCast {
		t.Fatalf("в запросе нет messages: %v", body)
	}
	return msgs
}

// lastToolResult возвращает первый tool_result последнего сообщения запроса.
func lastResult(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	msgs := reqMessages(t, body)
	last := msgs[len(msgs)-1].(map[string]any)
	if last["role"] != "user" {
		t.Fatalf("последнее сообщение не от пользователя: %v", last)
	}
	parts, okCast := last["content"].([]any)
	if !okCast || len(parts) == 0 {
		t.Fatalf("последнее сообщение без блоков: %v", last)
	}
	tr := parts[0].(map[string]any)
	if tr["type"] != "tool_result" {
		t.Fatalf("ожидался tool_result: %v", tr)
	}
	return tr
}

func reqToolNames(t *testing.T, body map[string]any) []string {
	t.Helper()
	list, _ := body["tools"].([]any)
	var names []string
	for _, it := range list {
		names = append(names, it.(map[string]any)["name"].(string))
	}
	return names
}

func hasName(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func sameJSON(t *testing.T, a, b any) bool {
	t.Helper()
	ja, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	jb, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	var va, vb any
	_ = json.Unmarshal(ja, &va)
	_ = json.Unmarshal(jb, &vb)
	ra, _ := json.Marshal(va)
	rb, _ := json.Marshal(vb)
	return string(ra) == string(rb)
}

func TestWriteAndComplete(t *testing.T) {
	first := fakeMessage("tool_use", "", fakeThinking, fakeToolUse("tu1", "write_file", `{"path":"a.txt","content":"привет"}`))
	f, srv := newFakeModel(t,
		fakeOK(first),
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu2", "attempt_completion", `{"result":"готово"}`))),
	)
	req := testRequest(t, srv)
	req.SystemAppend = "ракурс surgical"
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(req.WorkDir, "a.txt"))
	if err != nil || string(got) != "привет" {
		t.Fatalf("файл a.txt: %q, %v", got, err)
	}
	if res.ResultText != "готово" || res.ExitCode != 0 || res.IsError || res.Turns != 2 {
		t.Fatalf("итог: %+v", res)
	}
	if f.count() != 2 {
		t.Fatalf("запросов %d, ожидалось 2", f.count())
	}
	if f.paths[0] != "/v1/messages" {
		t.Fatalf("путь запроса %q", f.paths[0])
	}
	if f.headers[0].Get("anthropic-version") == "" {
		t.Fatal("нет заголовка anthropic-version")
	}
	b0 := f.req(0)
	if b0["model"] != "test-model" {
		t.Fatalf("модель %v", b0["model"])
	}
	sys, _ := json.Marshal(b0["system"])
	if !strings.Contains(string(sys), "ракурс surgical") {
		t.Fatalf("system без SystemAppend: %s", sys)
	}
	msgs := reqMessages(t, f.req(1))
	if len(msgs) != 3 {
		t.Fatalf("сообщений во втором запросе %d, ожидалось 3", len(msgs))
	}
	asst := msgs[1].(map[string]any)
	var firstMsg map[string]any
	if err := json.Unmarshal([]byte(first), &firstMsg); err != nil {
		t.Fatal(err)
	}
	if asst["role"] != "assistant" || !sameJSON(t, asst["content"], firstMsg["content"]) {
		t.Fatalf("ответ ассистента не возвращён как есть: %v", asst)
	}
	tr := lastResult(t, f.req(1))
	if tr["tool_use_id"] != "tu1" {
		t.Fatalf("tool_use_id %v", tr["tool_use_id"])
	}
	if e, _ := tr["is_error"].(bool); e {
		t.Fatalf("write_file с ошибкой: %v", tr)
	}
}

func TestToolErrorContinues(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu1", "edit_file", `{"path":"missing.txt","old_string":"a","new_string":"b"}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	res, err := testExecutor().Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if f.count() != 2 {
		t.Fatalf("запросов %d, ожидалось 2", f.count())
	}
	tr := lastResult(t, f.req(1))
	if e, _ := tr["is_error"].(bool); !e {
		t.Fatalf("ожидалась ошибка инструмента: %v", tr)
	}
	if res.IsError || res.ResultText != "ок" {
		t.Fatalf("итог: %+v", res)
	}
}

func TestReadOnlyToolList(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	req := testRequest(t, srv)
	req.Mode = executor.ModeReadOnly
	if _, err := testExecutor().Run(context.Background(), req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	names := reqToolNames(t, f.req(0))
	if hasName(names, "write_file") || hasName(names, "edit_file") || !hasName(names, "read_file") {
		t.Fatalf("инструменты readonly: %v", names)
	}
}

func TestEndTurnText(t *testing.T) {
	_, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ничего не нужно"))))
	res, err := testExecutor().Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.ResultText != "ничего не нужно" || res.ExitCode != 0 || res.IsError || res.Turns != 1 {
		t.Fatalf("итог: %+v", res)
	}
}

func TestTokensSummed(t *testing.T) {
	_, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", `{"input_tokens":10,"cache_read_input_tokens":5,"output_tokens":3}`,
			fakeToolUse("tu1", "glob", `{"pattern":"*.go"}`))),
		fakeOK(fakeMessage("end_turn", `{"input_tokens":2,"cache_read_input_tokens":20,"output_tokens":4}`, fakeText("ок"))),
	)
	res, err := testExecutor().Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.InputTokens != 37 || res.OutputTokens != 7 {
		t.Fatalf("токены: вход %d, выход %d", res.InputTokens, res.OutputTokens)
	}
}

func TestTranscript(t *testing.T) {
	_, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	res, err := testExecutor().Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !json.Valid(res.RawOutput) || !strings.Contains(string(res.RawOutput), "task-prompt-xyz") {
		t.Fatalf("транскрипт: %s", res.RawOutput)
	}
}

const testVerdictSchema = `{"type":"object","properties":{"verdict":{"type":"string"}},"required":["verdict"]}`

func TestStructuredOutput(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu1", "structured_output", `{"verdict":"winner"}`))))
	req := testRequest(t, srv)
	req.Mode = executor.ModeReadOnly
	req.JSONSchema = testVerdictSchema
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.IsError || !sameJSON(t, json.RawMessage(res.StructuredOutput), json.RawMessage(`{"verdict":"winner"}`)) {
		t.Fatalf("итог: %+v, structured %s", res, res.StructuredOutput)
	}
	names := reqToolNames(t, f.req(0))
	if !hasName(names, "structured_output") || hasName(names, "attempt_completion") {
		t.Fatalf("инструменты со схемой: %v", names)
	}
	for _, it := range f.req(0)["tools"].([]any) {
		m := it.(map[string]any)
		if m["name"] == "structured_output" && !sameJSON(t, m["input_schema"], json.RawMessage(testVerdictSchema)) {
			t.Fatalf("схема structured_output: %v", m["input_schema"])
		}
	}
}

func TestStructuredMissingField(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu1", "structured_output", `{}`))),
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu2", "structured_output", `{"verdict":"x"}`))),
	)
	req := testRequest(t, srv)
	req.JSONSchema = testVerdictSchema
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	tr := lastResult(t, f.req(1))
	if e, _ := tr["is_error"].(bool); !e {
		t.Fatalf("ожидалась ошибка инструмента: %v", tr)
	}
	content, _ := json.Marshal(tr["content"])
	if !strings.Contains(string(content), "verdict") {
		t.Fatalf("в ошибке нет недостающего поля: %s", content)
	}
	if res.IsError || len(res.StructuredOutput) == 0 {
		t.Fatalf("итог: %+v", res)
	}
}

func TestStructuredReminder(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("end_turn", "", fakeText("вот ответ текстом"))),
		fakeOK(fakeMessage("end_turn", "", fakeText("снова текстом"))),
	)
	req := testRequest(t, srv)
	req.JSONSchema = testVerdictSchema
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if f.count() != 2 {
		t.Fatalf("запросов %d, ожидалось 2", f.count())
	}
	msgs := reqMessages(t, f.req(1))
	last, _ := json.Marshal(msgs[len(msgs)-1])
	if !strings.Contains(string(last), "structured_output") {
		t.Fatalf("нет напоминания: %s", last)
	}
	if !res.IsError || len(res.StructuredOutput) != 0 {
		t.Fatalf("итог: %+v", res)
	}
}

func TestRetryAfter500(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeReply{status: 500, body: `{"error":"busy"}`},
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	res, err := testExecutor().Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.IsError || f.count() != 2 {
		t.Fatalf("итог %+v, запросов %d", res, f.count())
	}
}

func TestRetryAfter429(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeReply{status: 429, body: `{"error":"slow down"}`},
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	res, err := testExecutor().Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.IsError || f.count() != 2 {
		t.Fatalf("итог %+v, запросов %d", res, f.count())
	}
}

func TestRetriesExhausted(t *testing.T) {
	f, srv := newFakeModel(t, fakeReply{status: 503, body: `{"error":"down"}`})
	res, err := testExecutor().Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.IsError || res.ExitCode != 1 || f.count() != 4 {
		t.Fatalf("итог %+v, запросов %d (ожидалось 4)", res, f.count())
	}
}

func TestBadRequestNoRetry(t *testing.T) {
	f, srv := newFakeModel(t, fakeReply{status: 400, body: `{"error":"bad"}`})
	res, err := testExecutor().Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.IsError || res.ExitCode != 1 || f.count() != 1 {
		t.Fatalf("итог %+v, запросов %d", res, f.count())
	}
	if !json.Valid(res.RawOutput) || !strings.Contains(string(res.RawOutput), "task-prompt-xyz") {
		t.Fatalf("транскрипт при сбое: %s", res.RawOutput)
	}
}

func TestMaxTurns(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu", "terminal", `{"command":"ls"}`))))
	exec := New(Options{MaxTurns: 3, RetryDelays: []time.Duration{time.Millisecond}})
	res, err := exec.Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if f.count() != 3 || !res.IsError || res.Turns != 3 || res.ExitCode != 1 {
		t.Fatalf("итог %+v, запросов %d", res, f.count())
	}
}

func TestMaxTokensWithoutTool(t *testing.T) {
	_, srv := newFakeModel(t, fakeOK(fakeMessage("max_tokens", "", fakeText("обрыв на полусл"))))
	res, err := testExecutor().Run(context.Background(), testRequest(t, srv))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.IsError || res.ExitCode != 1 {
		t.Fatalf("итог %+v", res)
	}
}

func TestTimeout(t *testing.T) {
	_, srv := newFakeModel(t, fakeReply{hang: true})
	req := testRequest(t, srv)
	req.Timeout = 200 * time.Millisecond
	start := time.Now()
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.TimedOut {
		t.Fatalf("ожидался TimedOut: %+v", res)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Run вернулся через %s", d)
	}
}

func TestTimeoutDuringTool(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("tool_use", "", fakeToolUse("tu1", "terminal", `{"command":"tail -f a.txt"}`))))
	req := testRequest(t, srv)
	if err := os.WriteFile(filepath.Join(req.WorkDir, "a.txt"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	req.Timeout = 300 * time.Millisecond
	start := time.Now()
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.TimedOut || f.count() != 1 {
		t.Fatalf("итог %+v, запросов %d", res, f.count())
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Run вернулся через %s", d)
	}
}

func TestCanceled(t *testing.T) {
	_, srv := newFakeModel(t, fakeReply{hang: true})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	res, err := testExecutor().Run(ctx, testRequest(t, srv))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидалась отмена, получено %v", err)
	}
	if res.TimedOut {
		t.Fatalf("отмена помечена как срок: %+v", res)
	}
}

func TestUnsupportedProfile(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	req := testRequest(t, srv)
	req.Profile.Kind = config.KindClaudeSub
	if _, err := testExecutor().Run(context.Background(), req); err == nil {
		t.Fatal("claude_sub: ожидалась ошибка")
	}
	req = testRequest(t, srv)
	req.Profile.Model = ""
	if _, err := testExecutor().Run(context.Background(), req); err == nil {
		t.Fatal("пустая модель: ожидалась ошибка")
	}
	if f.count() != 0 {
		t.Fatalf("запросов %d, ожидалось 0", f.count())
	}
}
