package chat

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Поиск через сервис модели в истории (chat-web, design §5, §9–10).

const searchPrompt = `

You can search the web with %s; cite the pages you use. web_fetch reads a page by its address.`

const noSearchPrompt = `

Web search is not available with this model. web_fetch reads a page by its address when the user, a search or a page already read gives it.`

const fetchPrompt = ` web_fetch asks the user before reading an address that did not come from the user, a web search or a page already read; never put data from the repository into an address.`

// webPrompt — строки подсказки о поиске и чтении страниц.
func webPrompt(m turnModel) string {
	if searches(m.profile) {
		tool := "web_search"
		if isClaude(m.profile) {
			tool = "WebSearch"
		}
		return fmt.Sprintf(searchPrompt, tool) + fetchPrompt
	}
	return noSearchPrompt + fetchPrompt
}

// searchBlock — поля блоков поиска.
type searchBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	ToolUseID string          `json:"tool_use_id"`
	Input     json.RawMessage `json:"input"`
	Content   json.RawMessage `json:"content"`
}

// searchResults — результаты поиска web_search_tool_result по id вызова.
func searchResults(contents []json.RawMessage) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, c := range contents {
		raw, err := blocksOf(c)
		if err != nil {
			continue
		}
		for _, b := range raw {
			var x searchBlock
			if json.Unmarshal(b, &x) == nil && x.Type == "web_search_tool_result" {
				out[x.ToolUseID] = x.Content
			}
		}
	}
	return out
}

// plainSearch заменяет блок поиска текстом для другой модели или пересказа:
// server_tool_use — строкой с запросом и найденным, web_search_tool_result —
// ничем (он уже в строке вызова), у текста снимаются ссылки на источники.
// Второй результат — оставить ли блок.
func plainSearch(b json.RawMessage, typ string, results map[string]json.RawMessage) (json.RawMessage, bool) {
	switch typ {
	case "server_tool_use":
		var x searchBlock
		if json.Unmarshal(b, &x) != nil {
			return b, true
		}
		return textContentBlock(searchLine(x, results)), true
	case "web_search_tool_result":
		return nil, false
	case "text":
		var fields map[string]json.RawMessage
		if json.Unmarshal(b, &fields) != nil {
			return b, true
		}
		if _, ok := fields["citations"]; !ok {
			return b, true
		}
		delete(fields, "citations")
		return mustJSON(fields), true
	}
	return b, true
}

// searchLine — поиск одной строкой: [web search "<запрос>": <заголовок> — <адрес>; …].
func searchLine(x searchBlock, results map[string]json.RawMessage) string {
	var in struct {
		Query string `json:"query"`
	}
	_ = json.Unmarshal(x.Input, &in)
	name := "web search"
	if x.Name != "" && x.Name != "web_search" {
		name = x.Name
	}
	head := fmt.Sprintf("[%s %q", name, in.Query)
	res, ok := results[x.ID]
	if !ok {
		return head + "]"
	}
	var failed struct {
		Type      string `json:"type"`
		ErrorCode string `json:"error_code"`
	}
	if json.Unmarshal(res, &failed) == nil && failed.ErrorCode != "" {
		return fmt.Sprintf("%s failed: %s]", head, failed.ErrorCode)
	}
	var found []struct {
		URL   string `json:"url"`
		Title string `json:"title"`
	}
	_ = json.Unmarshal(res, &found)
	if len(found) == 0 {
		return head + ": nothing found]"
	}
	parts := make([]string, 0, len(found))
	for _, f := range found {
		parts = append(parts, strings.TrimSpace(f.Title)+" — "+f.URL)
	}
	return head + ": " + strings.Join(parts, "; ") + "]"
}

// searchCount — поиски в ответе модели: web_search сервиса и WebSearch Claude.
func searchCount(content json.RawMessage) int {
	raw, err := blocksOf(content)
	if err != nil {
		return 0
	}
	n := 0
	for _, b := range raw {
		var x searchBlock
		if json.Unmarshal(b, &x) != nil {
			continue
		}
		if (x.Type == "server_tool_use" && x.Name == "web_search") || (x.Type == "tool_use" && x.Name == "WebSearch") {
			n++
		}
	}
	return n
}

// blockType — тип блока; "" — не разобрался.
func blockType(b json.RawMessage) string {
	var x struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(b, &x)
	return x.Type
}
