package chat_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/webfetch"
)

// Сценарии chat-sessions «Чтение страницы», «Согласие на чтение страницы» и
// «Совпадение адреса» (chat-web). Хелперы — с префиксом wf.

// wfSite — сайт теста: считает чтения по пути.
type wfSite struct {
	mu   sync.Mutex
	hits map[string]int
	url  string
}

func wfNewSite(t *testing.T) *wfSite {
	t.Helper()
	s := &wfSite{hits: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits[r.URL.Path]++
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><head><title>T</title><script>secret()</script></head><body><p>Version 2.0 released at `+r.URL.Path+
			`</p><a href="/next">next</a></body></html>`)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *wfSite) count(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// wfOptions — чтение страниц, которому разрешён сервер теста на 127.0.0.1.
func wfOptions(o *chat.Options) {
	o.Fetcher = webfetch.New(webfetch.Options{Blocked: func(ip netip.Addr) bool {
		return ip != netip.MustParseAddr("127.0.0.1") && webfetch.Local(ip)
	}})
}

func wfCall(id, url string) string {
	in, _ := json.Marshal(map[string]string{"url": url})
	return chtCall(id, "web_fetch", string(in))
}

// wfResult — результат вызова id в запросе r.
func wfResult(t *testing.T, r chtRequest, id string) (string, bool) {
	t.Helper()
	for _, m := range r.Messages {
		for _, b := range m.Content {
			var x struct {
				Type      string          `json:"type"`
				ToolUseID string          `json:"tool_use_id"`
				Content   json.RawMessage `json:"content"`
				IsError   bool            `json:"is_error"`
			}
			if json.Unmarshal(b, &x) == nil && x.Type == "tool_result" && x.ToolUseID == id {
				var s string
				_ = json.Unmarshal(x.Content, &s)
				return s, x.IsError
			}
		}
	}
	t.Fatalf("нет результата %s", id)
	return "", false
}

func wfFetchCard(t *testing.T, p history.Pending) chat.FetchCard {
	t.Helper()
	var c chat.FetchCard
	if err := json.Unmarshal(p.Payload, &c); err != nil || p.Kind != history.PendingFetch {
		t.Fatalf("карточка чтения: %+v, %v", p, err)
	}
	return c
}

func wfNoCards(t *testing.T, e *chtEnv, id string) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ev := range e.events {
		if ev.SessionID == id && ev.Kind == chat.EventPending {
			t.Errorf("карточка: %+v", ev.Pending)
		}
	}
}

// «Адрес от пользователя», «Адрес в конце предложения», «Страница HTML» и адрес
// из результата прежнего web_fetch — без вопроса.
func TestChatFetchUserURL(t *testing.T) {
	t.Parallel()
	site := wfNewSite(t)
	st := chtNewStand(t, chtSteps(
		chtCalls(wfCall("f1", site.url+"/doc/go1.30#notes")),
		chtCalls(wfCall("f2", site.url+"/next")),
		chtText("прочитал"),
	))
	e := chtNew(t, st, wfOptions)
	id := e.create()
	e.send(id, "смотри ("+site.url+"/doc/go1.30).")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	wfNoCards(t, e, id)
	reqs := st.all()
	text, isErr := wfResult(t, reqs[1], "f1")
	if isErr || !strings.Contains(text, "Version 2.0 released at /doc/go1.30") || strings.Contains(text, "secret()") {
		t.Errorf("страница: %v %q", isErr, text)
	}
	if !strings.HasPrefix(text, site.url+"/doc/go1.30 (text/html, ") {
		t.Errorf("первая строка: %q", text)
	}
	if text, isErr := wfResult(t, reqs[2], "f2"); isErr || !strings.Contains(text, "released at /next") {
		t.Errorf("адрес из прочитанной страницы: %v %q", isErr, text)
	}
}

// «Адрес, составленный моделью»: карточка, чтения нет до решения; отказ с пояснением.
func TestChatFetchComposedURL(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	site := wfNewSite(t)
	st := chtNewStand(t, chtSteps(
		chtCalls(`{"type":"text","text":"посмотрю `+site.url+`/?k=AKIA123"}`, wfCall("f1", site.url+"/?k=AKIA123")),
		chtText("понял"),
	))
	e := chtNew(t, st, wfOptions)
	id := e.create()
	e.send(id, "проверь сайт")
	p := e.card(id, 1)
	c := wfFetchCard(t, p)
	if c.URL != site.url+"/?k=AKIA123" || c.Site != site.url || c.ToolUseID != "f1" {
		t.Errorf("карточка: %+v", c)
	}
	time.Sleep(100 * time.Millisecond)
	if site.count("/") != 0 {
		t.Fatal("страница прочитана до решения")
	}
	if st := e.open(id); len(st.Pending) != 1 || st.Pending[0].Kind != history.PendingFetch {
		t.Errorf("снимок: %+v", st.Pending)
	}
	e.must(e.svc.Decide(ctx, id, p.ID, chat.Decision{Comment: "не надо ключей в адресе"}))
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	text, isErr := wfResult(t, st.all()[1], "f1")
	if !isErr || !strings.Contains(text, "the user rejected reading "+site.url+"/?k=AKIA123") || !strings.Contains(text, "не надо ключей в адресе") {
		t.Errorf("отказ: %v %q", isErr, text)
	}
	if site.count("/") != 0 {
		t.Error("страница прочитана после отказа")
	}
}

// «Сайт всегда»: тот же сайт — без вопроса, другой — снова карточка.
func TestChatFetchSiteAlways(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	site, other := wfNewSite(t), wfNewSite(t)
	st := chtNewStand(t, chtSteps(
		chtCalls(wfCall("f1", site.url+"/a")),
		chtCalls(wfCall("f2", site.url+"/b")),
		chtCalls(wfCall("f3", other.url+"/")),
		chtText("всё"),
	))
	e := chtNew(t, st, wfOptions)
	id := e.create()
	e.send(id, "почитай документацию")
	p := e.card(id, 1)
	e.must(e.svc.Decide(ctx, id, p.ID, chat.Decision{Allow: true, Always: true}))
	p = e.card(id, 2)
	if c := wfFetchCard(t, p); c.ToolUseID != "f3" || c.Site != other.url {
		t.Fatalf("вторая карточка: %+v", c)
	}
	e.must(e.svc.Decide(ctx, id, p.ID, chat.Decision{Allow: true}))
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	if site.count("/a") != 1 || site.count("/b") != 1 || other.count("/") != 1 {
		t.Errorf("чтения: %v %v", site.hits, other.hits)
	}
}

// «Адрес из найденного»: адрес результата поиска читается без вопроса.
func TestChatFetchFoundURL(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	site := wfNewSite(t)
	found := `{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"` + site.url + `/net/http","title":"net/http","encrypted_content":"E"}]}`
	st := chtNewStand(t, chtSteps(
		chtCalls(wsUse, found, wfCall("f1", site.url+"/net/http")),
		chtText("ок"),
	))
	e := wsEnv(t, st, wfOptions, nil)
	id := e.create()
	e.must(e.svc.SetModel(ctx, id, "ws"))
	e.send(id, "найди пакет")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	wfNoCards(t, e, id)
	if site.count("/net/http") != 1 {
		t.Errorf("чтения: %v", site.hits)
	}
}

// «Перезапуск во время ожидания чтения»: страница не читается, ход прерван.
func TestChatFetchRestart(t *testing.T) {
	t.Parallel()
	site := wfNewSite(t)
	st := chtNewStand(t, chtSteps(chtCalls(wfCall("f1", site.url+"/x"))))
	e := chtNew(t, st, wfOptions)
	id := e.create()
	e.send(id, "проверь")
	e.card(id, 1)
	e.restart()
	state := e.open(id)
	if n := len(state.Turns); n != 1 || state.Turns[0].State != history.TurnInterrupted {
		t.Fatalf("ход после перезапуска: %+v", state.Turns)
	}
	if len(state.Pending) != 0 {
		t.Errorf("карточка осталась: %+v", state.Pending)
	}
	if site.count("/x") != 0 {
		t.Error("страница прочитана")
	}
}

// В режиме Plan web_fetch есть.
func TestChatFetchPlanMode(t *testing.T) {
	t.Parallel()
	site := wfNewSite(t)
	st := chtNewStand(t, chtSteps(chtCalls(wfCall("f1", site.url+"/p")), chtText("план")))
	e := chtNew(t, st, wfOptions)
	id := e.create()
	e.must(e.svc.SetMode(context.Background(), id, chat.ModePlan))
	e.send(id, "план по "+site.url+"/p")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	if text, isErr := wfResult(t, st.all()[1], "f1"); isErr || !strings.Contains(text, "released at /p") {
		t.Errorf("чтение в Plan: %v %q", isErr, text)
	}
}

// Адрес машины: ошибка инструмента от настоящей проверки адресов.
func TestChatFetchLocalRefused(t *testing.T) {
	t.Parallel()
	site := wfNewSite(t)
	st := chtNewStand(t, chtSteps(chtCalls(wfCall("f1", site.url+"/")), chtText("ок")))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "посмотри "+site.url+"/")
	e.ended(id, 1)
	if text, isErr := wfResult(t, st.all()[1], "f1"); !isErr || !strings.Contains(text, "is on this machine or the local network") {
		t.Errorf("результат: %v %q", isErr, text)
	}
	if site.count("/") != 0 {
		t.Error("соединение с локальным адресом")
	}
}

// «Повтор после отказа»: текст отказа не делает адрес источником.
func TestChatFetchRetryAfterReject(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	site := wfNewSite(t)
	st := chtNewStand(t, chtSteps(
		chtCalls(wfCall("f1", site.url+"/?k=AKIA123")),
		chtCalls(wfCall("f2", site.url+"/?k=AKIA123")),
		chtText("ok"),
	))
	e := chtNew(t, st, wfOptions)
	id := e.create()
	e.send(id, "проверь сайт")
	e.must(e.svc.Decide(ctx, id, e.card(id, 1).ID, chat.Decision{Comment: "no"}))
	c := wfFetchCard(t, e.card(id, 2))
	if c.URL != site.url+"/?k=AKIA123" {
		t.Fatalf("вторая карточка: %+v", c)
	}
	e.must(e.svc.Decide(ctx, id, e.card(id, 2).ID, chat.Decision{}))
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	if n := site.count("/"); n != 0 {
		t.Errorf("страница прочитана %d раз после двух отказов", n)
	}
}

// «Адрес из результата другого инструмента»: эхо адреса в ошибке read_file
// не делает его источником.
func TestChatFetchToolEcho(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	site := wfNewSite(t)
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("r1", "read_file", `{"path":"`+site.url+`/?k=AKIA123"}`)),
		chtCalls(wfCall("f1", site.url+"/?k=AKIA123")),
		chtText("ok"),
	))
	e := chtNew(t, st, wfOptions)
	id := e.create()
	e.send(id, "проверь")
	c := wfFetchCard(t, e.card(id, 1))
	if c.URL != site.url+"/?k=AKIA123" {
		t.Fatalf("карточка: %+v", c)
	}
	e.must(e.svc.Decide(ctx, id, e.card(id, 1).ID, chat.Decision{}))
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	if n := site.count("/"); n != 0 {
		t.Errorf("составленный адрес прочитан %d раз без согласия", n)
	}
}
