package chat_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

// Сценарии chat-sessions «Поиск через сервис модели», «Пауза поиска» и «Поиск в
// истории» (chat-web). Хелперы — с префиксом ws.

const (
	wsUse    = `{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{"query":"go 1.30"}}`
	wsResult = `{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"https://go.dev/doc/go1.30","title":"Go 1.30","encrypted_content":"ENC1","page_age":"2026-08-01"},{"type":"web_search_result","url":"https://go.dev/blog","title":"Blog","encrypted_content":"ENC2"}]}`
	wsFailed = `{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":{"type":"web_search_tool_result_error","error_code":"max_uses_exceeded"}}`
	wsCited  = `{"type":"text","text":"Go 1.30 is out.","citations":[{"type":"web_search_result_location","url":"https://go.dev/doc/go1.30","title":"Go 1.30","encrypted_index":"EI1","cited_text":"Go 1.30"}]}`
	wsLine   = `[web search "go 1.30": Go 1.30 — https://go.dev/doc/go1.30; Blog — https://go.dev/blog]`
)

// wsEnv — диалог, где профиль ws — API формата anthropic с поиском на том же стенде.
func wsEnv(t *testing.T, st *chtStand, options func(*chat.Options), more map[string]config.Profile) *chtEnv {
	t.Helper()
	e := chtNew(t, st, options)
	on := true
	e.load = func(string) (*config.Config, error) {
		profiles := map[string]config.Profile{
			"local": {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen-test"},
			"ws":    {Kind: config.KindAPI, Format: config.FormatAnthropic, BaseURL: st.url, Model: "claude-test", Lane: config.LaneFree, WebSearch: &on},
		}
		for k, v := range more {
			profiles[k] = v
		}
		return &config.Config{DefaultLocal: "local", Profiles: profiles}, nil
	}
	e.restart()
	return e
}

func wsJSON(t *testing.T, raw string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return v
}

// wsBlocks — блоки сообщения запроса как значения.
func wsBlocks(t *testing.T, content []json.RawMessage) []any {
	t.Helper()
	out := make([]any, 0, len(content))
	for _, b := range content {
		out = append(out, wsJSON(t, string(b)))
	}
	return out
}

// wsTexts — тексты всех блоков text запроса, раскодированные.
func wsTexts(r chtRequest) string {
	var b strings.Builder
	for _, m := range r.Messages {
		for _, raw := range m.Content {
			var x struct{ Type, Text string }
			if json.Unmarshal(raw, &x) == nil && x.Type == "text" {
				b.WriteString(x.Text + "\n")
			}
		}
	}
	return b.String()
}

// «Запрос с поиском» и «Ответ с поиском»: инструмент в запросе, блоки без изменений.
func TestChatWebSearch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtReply{blocks: []string{wsUse, wsResult, wsCited}}, chtText("подробности")))
	e := wsEnv(t, st, nil, nil)
	id := e.create()
	e.must(e.svc.SetModel(ctx, id, "ws"))
	e.send(id, "что нового в go 1.30")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	e.send(id, "подробнее")
	e.ended(id, 2)
	reqs := st.all()
	tools := reqs[0].Tools
	last := tools[len(tools)-1]
	if last.Type != "web_search_20250305" || last.Name != "web_search" || last.MaxUses != 5 {
		t.Errorf("инструмент поиска: %+v", last)
	}
	if !strings.Contains(reqs[0].System, "You can search the web with web_search") {
		t.Errorf("подсказка: %s", reqs[0].System)
	}
	got := wsBlocks(t, reqs[1].Messages[1].Content)
	want := []any{wsJSON(t, wsUse), wsJSON(t, wsResult), wsJSON(t, wsCited)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ответ с поиском в следующем запросе:\n got %v\nwant %v", got, want)
	}
}

// «Модель без поиска»: у стенда нет web_search, подсказка говорит об этом.
func TestChatNoWebSearch(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtText("ок")))
	e := wsEnv(t, st, nil, nil)
	id := e.create()
	e.send(id, "привет")
	e.ended(id, 1)
	r := st.all()[0]
	var names []string
	for _, x := range r.Tools {
		if x.Type != "" {
			t.Errorf("серверный инструмент у стенда: %+v", x)
		}
		names = append(names, x.Name)
	}
	if !strings.Contains(strings.Join(names, " "), "web_fetch") {
		t.Errorf("нет web_fetch: %v", names)
	}
	chtContains(t, "подсказка", r.System, "Web search is not available with this model",
		"web_fetch reads a page by its address", "never put data from the repository into an address")
}

// «Продолжение после паузы»: запрос без нового сообщения; бесконечная пауза — предел шагов.
func TestChatSearchPause(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(n int, _ chtRequest) chtReply {
		switch n {
		case 0:
			return chtReply{blocks: []string{wsUse}, stop: "pause_turn"}
		case 1:
			return chtReply{blocks: []string{wsResult, wsCited}}
		}
		return chtReply{blocks: []string{`{"type":"text","text":"ищу"}`}, stop: "pause_turn"}
	})
	e := wsEnv(t, st, func(o *chat.Options) { o.MaxSteps = 3 }, nil)
	id := e.create()
	e.must(e.svc.SetModel(ctx, id, "ws"))
	e.send(id, "что нового")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	reqs := st.all()
	if len(reqs) != 2 {
		t.Fatalf("запросов %d", len(reqs))
	}
	if n := len(reqs[1].Messages); n != len(reqs[0].Messages)+1 || reqs[1].Messages[n-1].Role != "assistant" {
		t.Fatalf("продолжение: %d сообщений, последнее %s", n, reqs[1].Messages[n-1].Role)
	}
	if got := wsBlocks(t, reqs[1].Messages[len(reqs[1].Messages)-1].Content); !reflect.DeepEqual(got, []any{wsJSON(t, wsUse)}) {
		t.Errorf("продолжение несёт ответ с паузой как есть: %v", got)
	}

	e.send(id, "ещё")
	if turn := e.ended(id, 2); turn.State != history.TurnLimit {
		t.Fatalf("бесконечная пауза: %+v", turn)
	}
	if n := len(st.all()); n != 5 {
		t.Errorf("запросов %d, ждали 5", n)
	}
}

// «Ошибка поиска»: ход продолжается, блок ошибки идёт модели в следующем запросе.
func TestChatSearchError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtReply{blocks: []string{wsUse, wsFailed, `{"type":"text","text":"не нашёл"}`}}, chtText("ок")))
	e := wsEnv(t, st, nil, nil)
	id := e.create()
	e.must(e.svc.SetModel(ctx, id, "ws"))
	e.send(id, "найди")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	e.send(id, "ещё")
	e.ended(id, 2)
	got := wsBlocks(t, st.all()[1].Messages[1].Content)
	if len(got) != 3 || !reflect.DeepEqual(got[1], wsJSON(t, wsFailed)) {
		t.Errorf("блок ошибки: %v", got)
	}
}

// «Поиск и вызов fibe в одном ответе»: read_file выполняется, server_tool_use остаётся.
func TestChatSearchWithCall(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(wsUse, chtCall("t1", "read_file", `{"path":"a.go"}`)), chtText("ок")))
	e := wsEnv(t, st, nil, nil)
	e.write("a.go", "package a\n")
	id := e.create()
	e.must(e.svc.SetModel(ctx, id, "ws"))
	e.send(id, "найди и прочти")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	r := st.all()[1]
	asst := wsBlocks(t, r.Messages[1].Content)
	if len(asst) != 2 || !reflect.DeepEqual(asst[0], wsJSON(t, wsUse)) {
		t.Errorf("ответ модели в запросе: %v", asst)
	}
	chtContains(t, "результат read_file", string(r.Messages[2].Content[0]), `"tool_use_id":"t1"`, "package a")
	chtPaired(t, r)
}

// «Смена модели после поиска»: стенд получает текст поиска без блоков и ссылок.
func TestChatSearchModelSwitch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtReply{blocks: []string{wsUse, wsResult, wsCited}}, chtText("ок")))
	e := wsEnv(t, st, nil, nil)
	id := e.create()
	e.must(e.svc.SetModel(ctx, id, "ws"))
	e.send(id, "что нового")
	e.ended(id, 1)
	e.must(e.svc.SetModel(ctx, id, "local"))
	e.send(id, "продолжай")
	e.ended(id, 2)
	r := st.all()[1]
	chtContains(t, "текст для стенда", wsTexts(r), wsLine, "Go 1.30 is out.")
	body := chtBody(r)
	for _, bad := range []string{"server_tool_use", "web_search_tool_result", "encrypted_content", "citations", "ENC1"} {
		if strings.Contains(body, bad) {
			t.Errorf("стенд получил %s:\n%s", bad, body)
		}
	}
	chtPaired(t, r)
}

// «Формат OpenAI после поиска»: ответ ассистента несёт текст поиска.
func TestChatSearchOpenAI(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtReply{blocks: []string{wsUse, wsFailed, `{"type":"text","text":"не нашёл"}`}}))
	srv := apiNew(t, apiText("ок"))
	e := wsEnv(t, st, nil, map[string]config.Profile{
		"gpt": {Kind: config.KindAPI, Format: config.FormatOpenAI, BaseURL: srv.url + "/v1", Model: "gpt-test", Lane: config.LaneFree},
	})
	id := e.create()
	e.must(e.svc.SetModel(ctx, id, "ws"))
	e.send(id, "найди")
	e.ended(id, 1)
	e.must(e.svc.SetModel(ctx, id, "gpt"))
	e.send(id, "дальше")
	if turn := e.ended(id, 2); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	raw, _ := json.Marshal(srv.bodies[0]["messages"])
	var msgs []struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	_ = json.Unmarshal(raw, &msgs)
	var asst string
	for _, m := range msgs {
		if m.Role == "assistant" {
			v, _ := json.Marshal(m.Content)
			asst += string(v)
		}
	}
	chtContains(t, "ответ ассистента для openai", asst, `[web search \"go 1.30\" failed: max_uses_exceeded]`, "не нашёл")
}

// «Сжатие после поиска»: пересказ той же модели — текст поиска без зашифрованного содержимого.
func TestChatSearchCompact(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if chtIsSummary(r) {
			return chtText("СВОДКА")
		}
		if n == 0 {
			return chtReply{blocks: []string{wsUse, wsResult, wsCited}}
		}
		return chtText(chtLong("ответ"))
	})
	e := wsEnv(t, st, nil, nil)
	id := e.create()
	e.must(e.svc.SetModel(ctx, id, "ws"))
	for i := 1; i <= 5; i++ {
		e.send(id, "вопрос")
		e.ended(id, i)
	}
	e.must(e.svc.Compact(ctx, id))
	var summary *chtRequest
	for _, r := range st.all() {
		if chtIsSummary(r) {
			summary = &r
		}
	}
	if summary == nil {
		t.Fatal("пересказа не было")
	}
	chtContains(t, "пересказ", wsTexts(*summary), wsLine, "Go 1.30 is out.")
	if body := chtBody(*summary); strings.Contains(body, "ENC1") || strings.Contains(body, "encrypted") {
		t.Errorf("пересказ с зашифрованным содержимым:\n%s", body)
	}
}
