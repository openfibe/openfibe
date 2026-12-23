package chat_test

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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native"
)

const chtWait = 30 * time.Second

// chtRequest — запрос, полученный фальшивым стендом.
type chtRequest struct {
	Model    string `json:"model"`
	System   string `json:"system"`
	Messages []struct {
		Role    string            `json:"role"`
		Content []json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Type        string          `json:"type"`
		Name        string          `json:"name"`
		MaxUses     int             `json:"max_uses"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"input_schema"`
	} `json:"tools"`
}

// last — последнее сообщение запроса одной строкой.
func (r chtRequest) last() string {
	m := r.Messages[len(r.Messages)-1]
	parts := []string{m.Role}
	for _, b := range m.Content {
		parts = append(parts, string(b))
	}
	return strings.Join(parts, " ")
}

// chtReply — ответ стенда: блоки, причина остановки, задержка до конца потока.
type chtReply struct {
	blocks []string
	stop   string
	status int
	reason string          // текст отказа; "" — stand refused
	input  int             // input_tokens; 0 — 10
	hold   <-chan struct{} // блоки уже отправлены, конец ответа ждёт
	broken bool            // поток обрывается после блоков
}

func chtText(text string) chtReply {
	return chtReply{blocks: []string{fmt.Sprintf(`{"type":"text","text":%q}`, text)}}
}

func chtCalls(calls ...string) chtReply { return chtReply{blocks: calls, stop: "tool_use"} }

func chtCall(id, name, input string) string {
	return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":%s}`, id, name, input)
}

func chtTerminal(id, command string) string {
	in, _ := json.Marshal(map[string]string{"command": command})
	return chtCall(id, "terminal", string(in))
}

// chtStand — фальшивый стенд: n-й запрос получает n-й ответ script.
type chtStand struct {
	mu       sync.Mutex
	requests []chtRequest
	asked    int    // запросы списка моделей
	dropped  int    // запросы, прерванные клиентом
	models   string // ответ на GET /v1/models; "" — 404
	script   func(n int, r chtRequest) chtReply
	url      string
}

func chtSteps(replies ...chtReply) func(int, chtRequest) chtReply {
	return func(n int, _ chtRequest) chtReply {
		if n < len(replies) {
			return replies[n]
		}
		return chtReply{status: http.StatusBadRequest}
	}
}

func chtNewStand(t *testing.T, script func(int, chtRequest) chtReply) *chtStand {
	t.Helper()
	st := &chtStand{script: script}
	srv := httptest.NewServer(st)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	st.url = srv.URL
	return st
}

func (st *chtStand) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		st.mu.Lock()
		st.asked++
		st.mu.Unlock()
		if st.models == "" || r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, st.models)
		return
	}
	data, _ := io.ReadAll(r.Body)
	var req chtRequest
	if err := json.Unmarshal(data, &req); err != nil {
		w.WriteHeader(http.StatusTeapot)
		return
	}
	st.mu.Lock()
	n := len(st.requests)
	st.requests = append(st.requests, req)
	reply := st.script(n, req)
	st.mu.Unlock()
	if reply.status != 0 {
		w.WriteHeader(reply.status)
		if reply.reason == "" {
			reply.reason = "stand refused"
		}
		_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":%q}}`, reply.reason)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(format string, args ...any) {
		_, _ = fmt.Fprintf(w, "data: "+format+"\n\n", args...)
		w.(http.Flusher).Flush()
	}
	if reply.input == 0 {
		reply.input = 10
	}
	send(`{"type":"message_start","message":{"usage":{"input_tokens":%d,"cache_read_input_tokens":5,"cache_creation_input_tokens":2}}}`, reply.input)
	for i, b := range reply.blocks {
		var x struct {
			Type, ID, Name, Text, Thinking string
			Input                          json.RawMessage
			Citations                      []json.RawMessage
		}
		_ = json.Unmarshal([]byte(b), &x)
		delta := func(kind, field, text string) {
			v, _ := json.Marshal(text)
			send(`{"type":"content_block_delta","index":%d,"delta":{"type":%q,%q:%s}}`, i, kind, field, v)
		}
		switch x.Type {
		case "text":
			send(`{"type":"content_block_start","index":%d,"content_block":{"type":"text","text":""}}`, i)
			for _, c := range x.Citations { // ссылки на источники (chat-web)
				send(`{"type":"content_block_delta","index":%d,"delta":{"type":"citations_delta","citation":%s}}`, i, c)
			}
			half := len([]rune(x.Text)) / 2
			delta("text_delta", "text", string([]rune(x.Text)[:half]))
			delta("text_delta", "text", string([]rune(x.Text)[half:]))
		case "thinking":
			send(`{"type":"content_block_start","index":%d,"content_block":{"type":"thinking","thinking":""}}`, i)
			delta("thinking_delta", "thinking", x.Thinking)
		case "tool_use", "server_tool_use":
			send(`{"type":"content_block_start","index":%d,"content_block":{"type":%q,"id":%q,"name":%q,"input":{}}}`, i, x.Type, x.ID, x.Name)
			delta("input_json_delta", "partial_json", string(x.Input))
		default: // web_search_tool_result и прочие — целиком в начале блока
			send(`{"type":"content_block_start","index":%d,"content_block":%s}`, i, b)
		}
		if reply.hold == nil {
			send(`{"type":"content_block_stop","index":%d}`, i)
		}
	}
	if reply.hold != nil {
		select {
		case <-reply.hold:
		case <-r.Context().Done():
			st.mu.Lock()
			st.dropped++
			st.mu.Unlock()
			return
		}
	}
	if reply.broken {
		return
	}
	stop := reply.stop
	if stop == "" {
		stop = "end_turn"
	}
	send(`{"type":"message_delta","delta":{"stop_reason":%q},"usage":{"output_tokens":7}}`, stop)
	send(`{"type":"message_stop"}`)
}

func (st *chtStand) all() []chtRequest {
	st.mu.Lock()
	defer st.mu.Unlock()
	return slices.Clone(st.requests)
}

// chtEnv — сервис над временной рабочей копией и журнал его событий.
type chtEnv struct {
	t       *testing.T
	root    string
	db      string
	stand   *chtStand
	options func(*chat.Options)
	store   *history.Store
	svc     *chat.Service
	cfgErr  error
	window  int                                  // context_window профилей
	clock   func() time.Time                     // часы журнала; nil — time.Now
	load    func(string) (*config.Config, error) // nil — config

	mu     sync.Mutex
	cond   *sync.Cond
	events []chat.Event
}

func chtNew(t *testing.T, stand *chtStand, options func(*chat.Options)) *chtEnv {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &chtEnv{t: t, root: root, db: filepath.Join(t.TempDir(), "sessions.db"), stand: stand, options: options}
	e.cond = sync.NewCond(&e.mu)
	e.start()
	t.Cleanup(e.shutdown)
	return e
}

func (e *chtEnv) config(string) (*config.Config, error) {
	local := config.Profile{Kind: config.KindLocalStand, BaseURL: e.stand.url, Model: "qwen-test", ContextWindow: e.window}
	other := local
	other.Model = "other-test"
	return &config.Config{DefaultLocal: "local", Profiles: map[string]config.Profile{
		"local": local, "other": other, "paid": {Kind: config.KindClaudeSub, BaseURL: e.stand.url, Model: "opus"}}}, e.cfgErr
}

func (e *chtEnv) start() {
	e.t.Helper()
	var err error
	if e.store, err = history.Open(context.Background(), e.db, e.clock); err != nil {
		e.t.Fatal(err)
	}
	// Настоящий claude тесты не запускают: платный вызов. Ходы Claude — с подделкой (claude_test.go).
	opts := chat.Options{Store: e.store, Config: e.config, Client: native.NewStreamClient(native.StreamOptions{RetryDelays: []time.Duration{}}),
		SnapshotRoot: filepath.Join(filepath.Dir(e.db), "snapshots"), Claude: filepath.Join(filepath.Dir(e.db), "no-claude")}
	if e.load != nil {
		opts.Config = e.load
	}
	if e.options != nil {
		e.options(&opts)
	}
	if e.svc, err = chat.New(context.Background(), opts); err != nil {
		e.t.Fatal(err)
	}
	e.svc.Subscribe(func(ev chat.Event) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.events = append(e.events, ev)
		e.cond.Broadcast()
	})
}

func (e *chtEnv) shutdown() {
	if e.svc != nil {
		_ = e.svc.Close()
		_ = e.store.Close()
		e.svc = nil
	}
}

// restart — приложение закрыли и открыли снова.
func (e *chtEnv) restart() {
	e.t.Helper()
	e.shutdown()
	e.mu.Lock()
	e.events = nil
	e.mu.Unlock()
	e.start()
}

func (e *chtEnv) create() string {
	e.t.Helper()
	x, err := e.svc.Create(context.Background(), e.root)
	if err != nil {
		e.t.Fatal(err)
	}
	return x.ID
}

func (e *chtEnv) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *chtEnv) send(id, text string) {
	e.t.Helper()
	e.must(e.svc.Send(context.Background(), id, text))
}

// wait ждёт, пока среди событий диалога не появится n подходящих; возвращает n-е.
func (e *chtEnv) wait(id string, n int, what string, match func(chat.Event) bool) chat.Event {
	e.t.Helper()
	timer := time.AfterFunc(chtWait, func() { e.cond.Broadcast() })
	defer timer.Stop()
	deadline := time.Now().Add(chtWait)
	e.mu.Lock()
	defer e.mu.Unlock()
	for {
		found := 0
		for _, ev := range e.events {
			if ev.SessionID == id && match(ev) {
				if found++; found == n {
					return ev
				}
			}
		}
		if !time.Now().Before(deadline) {
			e.t.Fatalf("не дождались: %s (№ %d)", what, n)
		}
		e.cond.Wait()
	}
}

// ended ждёт окончания хода turn.
func (e *chtEnv) ended(id string, turn int) history.Turn {
	e.t.Helper()
	return *e.wait(id, 1, fmt.Sprintf("конец хода %d", turn), func(ev chat.Event) bool {
		return ev.Kind == chat.EventTurn && ev.Turn.Number == turn && ev.Turn.State != history.TurnRunning
	}).Turn
}

// card ждёт n-ю карточку диалога.
func (e *chtEnv) card(id string, n int) history.Pending {
	e.t.Helper()
	return *e.wait(id, n, "карточка", func(ev chat.Event) bool { return ev.Kind == chat.EventPending }).Pending
}

func (e *chtEnv) open(id string) chat.State {
	e.t.Helper()
	st, err := e.svc.Open(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

// transcript — диалог одной строкой: роли и содержимое.
func (e *chtEnv) transcript(id string) string {
	e.t.Helper()
	var b strings.Builder
	for _, m := range e.open(id).Messages {
		fmt.Fprintf(&b, "%d %s %s\n", m.Turn, m.Role, m.Content)
	}
	return b.String()
}

func (e *chtEnv) path(name string) string { return filepath.Join(e.root, name) }

func (e *chtEnv) write(name, text string) {
	e.t.Helper()
	e.must(os.WriteFile(e.path(name), []byte(text), 0o600))
}

func (e *chtEnv) read(name string) string {
	data, err := os.ReadFile(e.path(name))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(data)
}

func chtContains(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s: нет %q в:\n%s", what, w, got)
		}
	}
}

// Сценарий «Задача без неясностей».
func TestChatTaskWithoutQuestions(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(`{"type":"text","text":"Читаю."}`, chtCall("t1", "read_file", `{"path":"a.go"}`),
			chtCall("t2", "edit_file", `{"path":"a.go","old_string":"func a","new_string":"func b"}`)),
		chtText("Готово."),
	))
	e := chtNew(t, st, nil)
	e.write("a.go", "package x\n\nfunc a() {}\n")
	id := e.create()
	if s := e.open(id).Session; s.Mode != chat.ModeBuild || s.Model != "local" || s.Repo != e.root {
		t.Fatalf("новый диалог: %+v", s)
	}
	e.send(id, "переименуй a в b")
	if got := e.ended(id, 1); got.State != history.TurnDone || got.EndedAt.IsZero() {
		t.Fatalf("ход: %+v", got)
	}
	if got := e.read("a.go"); got != "package x\n\nfunc b() {}\n" {
		t.Errorf("файл: %s", got)
	}
	state := e.open(id)
	if len(state.Messages) != 5 || len(state.Partial) != 0 || len(state.Pending) != 0 || state.Session.Title != "переименуй a в b" {
		t.Fatalf("состояние: %d сообщений, %+v", len(state.Messages), state.Session)
	}
	got := e.transcript(id)
	chtContains(t, "диалог", got, "переименуй a в b", `"old_string":"func a"`, "func a() {}", `"tool_use_id":"t2"`, "Готово.")
	if m := state.Messages[1]; m.Model != "local" || m.InputTokens != 12 || m.CachedTokens != 5 || m.OutputTokens != 7 {
		t.Errorf("токены ответа: %+v", m)
	}
	reqs := st.all()
	if len(reqs) != 2 {
		t.Fatalf("запросов %d", len(reqs))
	}
	var names []string
	for _, x := range reqs[0].Tools {
		names = append(names, x.Name)
	}
	if want := "read_file write_file edit_file grep glob terminal list_sessions read_session swarm_status stop_swarm implement_spec explore web_fetch ask_user"; strings.Join(names, " ") != want {
		t.Errorf("инструменты: %v", names)
	}
	if reqs[0].Model != "qwen-test" || reqs[0].System == "" {
		t.Errorf("запрос: модель %q, промпт %q", reqs[0].Model, reqs[0].System)
	}
	// Оба результата — одним сообщением и по порядку.
	if m := reqs[1].Messages; len(m) != 3 || len(m[2].Content) != 2 || !strings.Contains(string(m[2].Content[0]), `"t1"`) || !strings.Contains(string(m[2].Content[1]), `"t2"`) {
		t.Errorf("второй запрос: %s", reqs[1].last())
	}
}

// Сценарий «Ответ виден до окончания» и согласованность снимка с событиями.
func TestChatPartialReplyVisible(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	st := chtNewStand(t, chtSteps(chtReply{blocks: []string{`{"type":"thinking","thinking":"думаю"}`, `{"type":"text","text":"первая часть"}`}, hold: hold}))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "привет")
	e.wait(id, 3, "части ответа", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta && ev.Delta.Text != "" })
	state := e.open(id)
	if len(state.Partial) != 2 || state.Partial[0].Kind != native.StreamThinking || state.Partial[0].Text != "думаю" ||
		state.Partial[1].Kind != native.StreamText || state.Partial[1].Text != "первая часть" {
		t.Errorf("накопленное: %+v", state.Partial)
	}
	if len(state.Messages) != 1 || state.Turns[0].State != history.TurnRunning {
		t.Errorf("снимок во время ответа: %+v", state)
	}
	close(hold)
	e.ended(id, 1)
	e.mu.Lock()
	defer e.mu.Unlock()
	seen := false
	for i, ev := range e.events {
		if ev.Seq != uint64(i+1) {
			t.Fatalf("событие %d имеет номер %d", i, ev.Seq)
		}
		if ev.Kind == chat.EventMessage && ev.Message.Role == "assistant" {
			seen = ev.Seq > state.Seq
		}
	}
	if !seen {
		t.Errorf("ответ не новее снимка с номером %d", state.Seq)
	}
}

// Сценарий «Сбой модели».
func TestChatModelFailure(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("t1", "write_file", `{"path":"made.txt","content":"x"}`)),
		chtReply{status: http.StatusInternalServerError},
		chtText("продолжаю"),
	))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "создай файл")
	if got := e.ended(id, 1); got.State != history.TurnFailed || !strings.Contains(got.Reason, "stand refused") {
		t.Fatalf("ход: %+v", got)
	}
	if e.read("made.txt") != "x" {
		t.Error("сделанное пропало")
	}
	chtContains(t, "диалог", e.transcript(id), `"tool_use_id":"t1"`)
	e.send(id, "ещё раз")
	if got := e.ended(id, 2); got.State != history.TurnDone {
		t.Fatalf("второй ход: %+v", got)
	}
	// Прежние вызовы и результаты остались в запросе, а текст стоит после результатов.
	last := st.all()[2]
	if len(last.Messages) != 3 || !strings.Contains(last.last(), "ещё раз") || strings.Index(last.last(), "tool_result") > strings.Index(last.last(), "ещё раз") {
		t.Errorf("запрос после сбоя: %s", last.last())
	}
}

func TestChatReplyCutOff(t *testing.T) {
	t.Parallel()
	cut := chtText("начало")
	cut.stop = "max_tokens"
	e := chtNew(t, chtNewStand(t, chtSteps(cut)), nil)
	id := e.create()
	e.send(id, "пиши")
	if got := e.ended(id, 1); got.State != history.TurnFailed || !strings.Contains(got.Reason, "cut off") {
		t.Errorf("ход: %+v", got)
	}
	chtContains(t, "диалог", e.transcript(id), "начало")
}

// Сценарий «Предел шагов».
func TestChatStepLimit(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(n int, _ chtRequest) chtReply {
		if n == 5 {
			return chtText("всё")
		}
		return chtCalls(chtCall(fmt.Sprintf("t%d", n), "glob", `{"pattern":"*"}`))
	})
	e := chtNew(t, st, func(o *chat.Options) { o.MaxSteps = 3 })
	id := e.create()
	e.send(id, "работай")
	if got := e.ended(id, 1); got.State != history.TurnLimit || !strings.Contains(got.Reason, "3") {
		t.Fatalf("ход: %+v", got)
	}
	if n := len(st.all()); n != 3 {
		t.Fatalf("запросов %d", n)
	}
	chtContains(t, "диалог", e.transcript(id), `"tool_use_id":"t2"`)
	e.send(id, "продолжай")
	if got := e.ended(id, 2); got.State != history.TurnDone {
		t.Fatalf("второй ход: %+v", got)
	}
	reqs := st.all()
	if strings.Contains(reqs[3].last(), "interrupted") || len(reqs[3].Messages) != 7 {
		t.Errorf("продолжение не с того же места: %d сообщений, %s", len(reqs[3].Messages), reqs[3].last())
	}
}

// Сценарий «Остановка во время команды».
func TestChatStopDuringCommand(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("t1", "write_file", `{"path":"made.txt","content":"x"}`),
			chtTerminal("t2", "(sleep 3; touch late.txt) & touch began.txt; wait"),
			chtCall("t3", "write_file", `{"path":"never.txt","content":"x"}`)),
		chtText("дальше"),
	))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "работай")
	p := e.card(id, 1)
	e.must(e.svc.Decide(context.Background(), id, p.ID, chat.Decision{Allow: true}))
	start := time.Now()
	for e.read("began.txt") != "" {
		if time.Since(start) > chtWait {
			t.Fatal("команда не началась")
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.must(e.svc.Stop(context.Background(), id))
	if state := e.open(id); state.Turns[0].State != history.TurnStopped {
		t.Fatalf("после Stop ход %+v", state.Turns[0])
	}
	if e.read("made.txt") != "x" {
		t.Error("сделанная правка пропала")
	}
	chtContains(t, "диалог", e.transcript(id), `"tool_use_id":"t2"`, "interrupted")
	e.send(id, "продолжай")
	e.ended(id, 2)
	// Вызов, до которого не дошло, закрыт в запросе, но не выдуман в диалоге.
	last := st.all()[1].last()
	if strings.Count(last, "tool_result") != 3 || !strings.Contains(last, `"t3"`) {
		t.Errorf("запрос после остановки: %s", last)
	}
	if strings.Contains(e.transcript(id), `"tool_use_id":"t3"`) {
		t.Error("в диалог записан несуществующий результат")
	}
	time.Sleep(time.Until(start.Add(3500 * time.Millisecond)))
	for _, f := range []string{"late.txt", "never.txt"} {
		if _, err := os.Stat(e.path(f)); err == nil {
			t.Errorf("появился %s", f)
		}
	}
}

func TestChatStopDuringReplyKeepsText(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(n int, _ chtRequest) chtReply {
		if n == 0 {
			r := chtReply{blocks: []string{`{"type":"thinking","thinking":"мысль"}`, `{"type":"text","text":"половина ответа"}`}}
			r.hold = make(chan struct{})
			return r
		}
		return chtText("ок")
	})
	e := chtNew(t, st, nil)
	id := e.create()
	e.must(e.svc.Stop(context.Background(), id)) // хода нет — не ошибка
	e.send(id, "пиши")
	e.wait(id, 3, "текст", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta && ev.Delta.Text != "" })
	e.must(e.svc.Stop(context.Background(), id))
	state := e.open(id)
	if len(state.Messages) != 2 || strings.Contains(string(state.Messages[1].Content), "мысль") || state.Messages[1].Role != "assistant" || !strings.Contains(string(state.Messages[1].Content), "половина ответа") || len(state.Partial) != 0 {
		t.Errorf("после остановки: %s, %+v", e.transcript(id), state.Partial)
	}
	e.send(id, "дальше")
	if got := e.ended(id, 2); got.State != history.TurnDone {
		t.Errorf("следующий ход: %+v", got)
	}
}

// Сценарии «Два сообщения подряд» и «Остановка с очередью».
func TestChatQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hold := make(chan struct{})
	first := chtText("первый")
	first.hold = hold
	st := chtNewStand(t, func(n int, _ chtRequest) chtReply {
		switch n {
		case 0:
			return first
		case 2:
			r := chtText("третий")
			r.hold = make(chan struct{})
			return r
		}
		return chtText("ответ")
	})
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "раз")
	e.send(id, "два")
	e.send(id, "лишнее")
	e.send(id, "три")
	q := e.open(id).Queue
	if len(q) != 3 || q[0].Text != "два" || q[2].Text != "три" {
		t.Fatalf("очередь: %+v", q)
	}
	e.must(e.svc.Unqueue(ctx, id, q[1].ID))
	if err := e.svc.Unqueue(ctx, id, q[1].ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("повторное удаление из очереди: %v", err)
	}
	close(hold)
	e.ended(id, 2)
	last := st.all()[1].last()
	if i, j := strings.Index(last, "два"), strings.Index(last, "три"); i < 0 || j < i || strings.Contains(last, "лишнее") {
		t.Errorf("запрос с очередью: %s", last)
	}
	state := e.open(id)
	if len(state.Queue) != 0 || len(state.Messages) != 5 {
		t.Errorf("после отправки: очередь %+v, сообщений %d", state.Queue, len(state.Messages))
	}

	e.send(id, "четыре")
	e.send(id, "пять")
	e.wait(id, 1, "часть третьего ответа", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta && ev.Delta.Text == "тре" })
	e.must(e.svc.Stop(ctx, id))
	time.Sleep(200 * time.Millisecond)
	state = e.open(id)
	if len(state.Queue) != 1 || state.Queue[0].Text != "пять" || len(state.Turns) != 3 {
		t.Fatalf("после остановки: очередь %+v, ходов %d", state.Queue, len(state.Turns))
	}
	e.send(id, "шесть")
	e.ended(id, 4)
	last = st.all()[3].last()
	if i, j := strings.Index(last, "пять"), strings.Index(last, "шесть"); i < 0 || j < i {
		t.Errorf("запрос после остановки: %s", last)
	}
}

func TestChatQueueWaitsAfterFailure(t *testing.T) {
	t.Parallel()
	// Ответ со сбоем задержан картой команды: так очередь успевает наполниться.
	st := chtNewStand(t, chtSteps(chtCalls(chtTerminal("t1", "echo a; echo b")), chtReply{status: http.StatusBadRequest}))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "раз")
	p := e.card(id, 1)
	e.send(id, "два")
	e.must(e.svc.Decide(context.Background(), id, p.ID, chat.Decision{Allow: true}))
	e.ended(id, 1)
	time.Sleep(200 * time.Millisecond)
	if state := e.open(id); len(state.Queue) != 1 || len(state.Turns) != 1 {
		t.Errorf("после сбоя: очередь %+v, ходов %d", state.Queue, len(state.Turns))
	}
}

// Сценарий «Правка в режиме Plan».
func TestChatPlanMode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("t1", "edit_file", `{"path":"a.txt","old_string":"x","new_string":"y"}`),
			chtCall("t2", "write_file", `{"path":"b.txt","content":"x"}`),
			chtTerminal("t3", "touch c.txt"), chtTerminal("t4", "cat a.txt")),
		chtText("план"), chtText("сборка"),
	))
	e := chtNew(t, st, nil)
	e.write("a.txt", "x")
	id := e.create()
	if err := e.svc.SetMode(ctx, id, "other"); err == nil {
		t.Error("неизвестный режим принят")
	}
	e.must(e.svc.SetMode(ctx, id, chat.ModePlan))
	e.send(id, "как чинить?")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if entries, _ := os.ReadDir(e.root); len(entries) != 1 || e.read("a.txt") != "x" {
		t.Errorf("рабочая копия изменена: %v", entries)
	}
	results := st.all()[1].last()
	if strings.Count(results, `"is_error":true`) != 3 || !strings.Contains(results, "exit=0") {
		t.Errorf("результаты: %s", results)
	}
	if state := e.open(id); len(state.Pending) != 0 {
		t.Errorf("карточки: %+v", state.Pending)
	}
	e.must(e.svc.SetMode(ctx, id, chat.ModeBuild))
	e.send(id, "чини")
	e.ended(id, 2)
	reqs := st.all()
	if reqs[0].System == reqs[2].System || len(reqs[0].Tools) >= len(reqs[2].Tools) {
		t.Errorf("режимы неотличимы: инструментов %d и %d", len(reqs[0].Tools), len(reqs[2].Tools))
	}
}

func TestChatCompletionToolIsUnknown(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("t1", "attempt_completion", `{"result":"x"}`)), chtText("ок")))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "раз")
	e.ended(id, 1)
	chtContains(t, "результат", st.all()[1].last(), "unknown tool", `"is_error":true`)
}

func TestChatSendErrorsChangeNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps())
	e := chtNew(t, st, nil)
	id := e.create()
	for _, text := range []string{"", " \n"} {
		if err := e.svc.Send(ctx, id, text); err == nil {
			t.Errorf("пустое сообщение %q принято", text)
		}
	}
	for _, model := range []string{"", "missing", "paid"} {
		e.must(e.svc.SetModel(ctx, id, model))
		if err := e.svc.Send(ctx, id, "привет"); err == nil {
			t.Errorf("модель %q принята", model)
		}
	}
	e.must(e.svc.SetModel(ctx, id, "local"))
	e.cfgErr = errors.New("config is broken")
	if err := e.svc.Send(ctx, id, "привет"); err == nil || !strings.Contains(err.Error(), "config is broken") {
		t.Errorf("сбой конфигурации: %v", err)
	}
	if err := e.svc.Send(ctx, "missing", "привет"); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("нет диалога: %v", err)
	}
	if state := e.open(id); len(state.Messages)+len(state.Turns)+len(state.Queue) != 0 || state.Session.Title != "" {
		t.Errorf("после отказов: %+v", state)
	}
	if n := len(st.all()); n != 0 {
		t.Errorf("запросов %d", n)
	}
}

func TestChatSettersAndDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := chtNew(t, chtNewStand(t, func(int, chtRequest) chtReply {
		return chtReply{blocks: []string{`{"type":"text","text":"ab"}`}, hold: make(chan struct{})}
	}), nil)
	id := e.create()
	e.must(e.svc.SetTitle(ctx, id, "имя"))
	e.must(e.svc.SetDraft(ctx, id, "черновик"))
	e.must(e.svc.SetSlider(ctx, id, "quality"))
	e.must(e.svc.SetModel(ctx, id, "other"))
	if err := e.svc.SetTitle(ctx, id, " "); err == nil {
		t.Error("пустое название принято")
	}
	ev := e.wait(id, 4, "событие настройки", func(ev chat.Event) bool { return ev.Kind == chat.EventSession })
	if s := ev.Session; s.Title != "имя" || s.Draft != "черновик" || s.Slider != "quality" || s.Model != "other" || s.Mode != chat.ModeBuild {
		t.Errorf("настройки: %+v", s)
	}
	if list, err := e.svc.List(ctx, e.root, "ИМ"); err != nil || len(list) != 1 || list[0].ID != id {
		t.Errorf("список: %v, %v", list, err)
	}
	if err := e.svc.SetModel(ctx, id, "local"); err != nil {
		t.Fatal(err)
	}
	e.send(id, "привет")
	e.wait(id, 1, "ответ", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta })
	e.must(e.svc.Delete(ctx, id))
	e.wait(id, 1, "удаление", func(ev chat.Event) bool { return ev.Kind == chat.EventDeleted })
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		st := e.stand
		st.mu.Lock()
		stopped := st.dropped == len(st.requests)
		st.mu.Unlock()
		if stopped {
			break
		}
		if time.Since(start) > chtWait {
			t.Fatal("запрос удалённого диалога не прерван")
		}
	}
	if _, err := e.svc.Open(ctx, id); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("удалённый диалог: %v", err)
	}
}

// Сценарий «Смена модели посреди диалога»: рассуждения прежней модели не уходят новой.
func TestChatModelSwitch(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtReply{blocks: []string{`{"type":"thinking","thinking":"тайное"}`, `{"type":"text","text":"первый ответ"}`}},
		chtReply{blocks: []string{`{"type":"thinking","thinking":"только мысль"}`}}, chtText("третий ответ")))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "раз")
	e.ended(id, 1)
	e.send(id, "два")
	e.ended(id, 2)
	e.must(e.svc.SetModel(context.Background(), id, "other"))
	e.send(id, "три")
	e.ended(id, 3)
	reqs := st.all()
	same, _ := json.Marshal(reqs[1].Messages)
	changed, _ := json.Marshal(reqs[2].Messages)
	chtContains(t, "та же модель", string(same), "тайное", "первый ответ")
	chtContains(t, "другая модель", string(changed), "первый ответ", "два", "три")
	// Ставший пустым ответ пропущен, а роли по-прежнему чередуются.
	if len(reqs[2].Messages) != 3 || reqs[2].Messages[2].Role != "user" || len(reqs[2].Messages[2].Content) != 2 {
		t.Errorf("сообщения для другой модели: %s", changed)
	}
	if strings.Contains(string(changed), "тайное") || strings.Contains(string(changed), "только мысль") || reqs[2].Model != "other-test" {
		t.Errorf("запрос другой модели %s: %s", reqs[2].Model, changed)
	}
}

func TestChatClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := chtNew(t, chtNewStand(t, func(int, chtRequest) chtReply {
		return chtReply{blocks: []string{`{"type":"text","text":"ab"}`}, hold: make(chan struct{})}
	}), nil)
	id := e.create()
	e.send(id, "привет")
	e.must(e.svc.Close())
	if err := e.svc.Send(ctx, id, "ещё"); !errors.Is(err, chat.ErrClosed) {
		t.Errorf("Send: %v", err)
	}
	if _, err := e.svc.Create(ctx, e.root); !errors.Is(err, chat.ErrClosed) {
		t.Errorf("Create: %v", err)
	}
	// Ход, оборванный закрытием, после запуска показан прерванным.
	e.restart()
	if state := e.open(id); state.Turns[0].State != history.TurnInterrupted {
		t.Errorf("ход после запуска: %+v", state.Turns[0])
	}
}

func TestChatQueueGoesAfterLimit(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtTerminal("t1", "echo a; echo b")), chtText("ок")))
	e := chtNew(t, st, func(o *chat.Options) { o.MaxSteps = 1 })
	id := e.create()
	e.send(id, "раз")
	p := e.card(id, 1)
	e.send(id, "два")
	e.must(e.svc.Decide(context.Background(), id, p.ID, chat.Decision{Allow: true}))
	if got := e.ended(id, 1); got.State != history.TurnLimit {
		t.Fatalf("первый ход: %+v", got)
	}
	e.ended(id, 2)
	chtContains(t, "запрос после предела", st.all()[1].last(), "два")
}

// Повтор запроса: показанная часть оборванного ответа пропадает.
func TestChatRetryDropsPartial(t *testing.T) {
	t.Parallel()
	again := chtText("целое")
	again.hold = make(chan struct{})
	st := chtNewStand(t, chtSteps(chtReply{blocks: chtText("обрыв").blocks, broken: true}, again))
	e := chtNew(t, st, func(o *chat.Options) {
		o.Client = native.NewStreamClient(native.StreamOptions{RetryDelays: []time.Duration{time.Millisecond}})
	})
	id := e.create()
	e.send(id, "пиши")
	e.wait(id, 4, "текст повтора", func(ev chat.Event) bool {
		return ev.Kind == chat.EventDelta && ev.Delta.Text != "" && ev.Delta.Kind == native.StreamText
	})
	if p := e.open(id).Partial; len(p) != 1 || p[0].Text != "целое" {
		t.Errorf("накопленное после повтора: %+v", p)
	}
	e.must(e.svc.Stop(context.Background(), id))
}

// Файлы, созданные оркестратором, остаются своими и после смены режима.
func TestChatOwnFilesSurviveModes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("t1", "write_file", `{"path":"tmp.txt","content":"x"}`)), chtText("ок"),
		chtText("план"),
		chtCalls(chtTerminal("t2", "rm tmp.txt")), chtText("ок"),
	))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "создай")
	e.ended(id, 1)
	e.must(e.svc.SetMode(ctx, id, chat.ModePlan))
	e.send(id, "подумай")
	e.ended(id, 2)
	e.must(e.svc.SetMode(ctx, id, chat.ModeBuild))
	e.send(id, "убери")
	if got := e.ended(id, 3); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if _, err := os.Stat(e.path("tmp.txt")); err == nil {
		t.Error("свой файл не удалён")
	}
}

func TestChatCommandTimeout(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtTerminal("t1", "echo begin; sleep 5")), chtText("ок")))
	e := chtNew(t, st, func(o *chat.Options) { o.CommandTimeout = 300 * time.Millisecond })
	id := e.create()
	e.send(id, "раз")
	p := e.card(id, 1)
	// Пока ждём человека, показанного ответа уже нет: он стал сообщением.
	if part := e.open(id).Partial; len(part) != 0 {
		t.Errorf("накопленное при ожидании: %+v", part)
	}
	e.must(e.svc.Decide(context.Background(), id, p.ID, chat.Decision{Allow: true}))
	e.ended(id, 1)
	chtContains(t, "результат", st.all()[1].last(), "timed out after 300ms", "begin")
}
