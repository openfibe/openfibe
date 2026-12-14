package chat

import (
	"encoding/json"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// «Совпадение адреса»: якорь, пунктуация вокруг адреса, порт по умолчанию и
// регистр хоста не важны; путь и запрос — точно.
func TestWebSourceMatch(t *testing.T) {
	msgs := []history.Message{
		{Role: "user", Content: json.RawMessage(`[{"type":"text","text":"смотри (https://Go.DEV:443/doc/go1.30). И http://example.com:80/a?b=1, ещё [https://x.org/p_(q)]"}]`)},
		{Role: "assistant", Content: json.RawMessage(`[{"type":"text","text":"а вот https://model.example/secret"},{"type":"tool_use","id":"t","name":"web_fetch","input":{"url":"https://input.example/"}}]`)},
		{Role: "user", Content: json.RawMessage(`[{"type":"tool_result","tool_use_id":"t","content":"see https://result.example/r."}]`)},
		{Role: "assistant", Content: json.RawMessage(`[{"type":"web_search_tool_result","tool_use_id":"s","content":[{"type":"web_search_result","url":"https://found.example/f","title":"F"}]},{"type":"text","text":"x","citations":[{"type":"web_search_result_location","url":"https://cited.example/c"}]}]`)},
	}
	src := webSources(msgs)
	for _, u := range []string{"https://go.dev/doc/go1.30#notes", "HTTPS://go.dev/doc/go1.30", "http://example.com/a?b=1",
		"https://x.org/p_(q)", "https://result.example/r", "https://found.example/f", "https://cited.example/c"} {
		if !src[normalizeURL(u)] {
			t.Errorf("%s не найден среди %v", u, src)
		}
	}
	for _, u := range []string{"https://go.dev/doc/go1.30/", "https://go.dev/doc/Go1.30", "http://example.com/a?b=2",
		"https://model.example/secret", "https://input.example/", "http://go.dev/doc/go1.30"} {
		if src[normalizeURL(u)] {
			t.Errorf("%s не должен считаться известным", u)
		}
	}
}

// «Число поисков»: блоки web_search и вызовы WebSearch Claude, откаченные — тоже.
func TestUsageSearches(t *testing.T) {
	msgs := []history.Message{
		{Role: "assistant", Model: "ws", Content: json.RawMessage(`[{"type":"server_tool_use","id":"a","name":"web_search","input":{}},{"type":"server_tool_use","id":"b","name":"web_search","input":{}},{"type":"server_tool_use","id":"c","name":"code_execution","input":{}}]`)},
		{Role: "assistant", Model: "ws", RevertedBy: 1, Content: json.RawMessage(`[{"type":"server_tool_use","id":"d","name":"web_search","input":{}}]`)},
		{Role: "assistant", Model: "opus", Content: json.RawMessage(`[{"type":"tool_use","id":"e","name":"WebSearch","input":{}},{"type":"tool_use","id":"f","name":"read_file","input":{}}]`)},
		{Role: "user", Content: json.RawMessage(`[{"type":"text","text":"server_tool_use web_search"}]`)},
	}
	u := usageOf(nil, msgs, nil, nil)
	got := map[string]int{}
	for _, m := range u.Models {
		got[m.Model] = m.Searches
	}
	if got["ws"] != 3 || got["opus"] != 1 {
		t.Errorf("поиски: %v", got)
	}
}
