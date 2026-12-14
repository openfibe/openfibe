package native

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// Тесты поиска через сервис модели (change chat-web, design §2–3).

// «Запрос с поиском»: серверный инструмент идёт после инструментов fibe.
func TestStreamWebSearchTool(t *testing.T) {
	srv, url := stcNew(t, stcSSE(stcHello("ok")))
	req := stcReq(url)
	req.Tools = []tools.Spec{{Name: "read_file", Description: "d", InputSchema: json.RawMessage(`{"type":"object"}`)}}
	req.WebSearch = true
	if _, err := stcClient(0).Send(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := srv.bodies[0]["tools"].([]any)
	if len(got) != 2 {
		t.Fatalf("tools %v", srv.bodies[0]["tools"])
	}
	if got[0].(map[string]any)["name"] != "read_file" {
		t.Errorf("first tool %v", got[0])
	}
	want := map[string]any{"type": "web_search_20250305", "name": "web_search", "max_uses": float64(5)}
	if !reflect.DeepEqual(got[1], want) {
		t.Errorf("search tool %v", got[1])
	}

	// Без поиска и без инструментов поле tools не шлётся.
	req = stcReq(url)
	if _, err := stcClient(0).Send(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := srv.bodies[1]["tools"]; ok {
		t.Errorf("tools without search: %v", srv.bodies[1]["tools"])
	}
	// Поиск без инструментов fibe.
	req.WebSearch = true
	if _, err := stcClient(0).Send(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := srv.bodies[2]["tools"].([]any); len(got) != 1 {
		t.Errorf("tools %v", srv.bodies[2]["tools"])
	}
}

const stcSearchResult = `{"type":"web_search_tool_result","tool_use_id":"srvtoolu_1","content":[{"type":"web_search_result","url":"https://go.dev/doc/go1.30","title":"Go 1.30","encrypted_content":"ENC1","page_age":"2026-08-01"}]}`

// «Ответ с поиском»: блоки поиска, текст со ссылками и число поисков без потерь.
func TestStreamWebSearchReply(t *testing.T) {
	cit1 := `{"type":"web_search_result_location","url":"https://go.dev/doc/go1.30","title":"Go 1.30","encrypted_index":"EI1","cited_text":"Go 1.30 is out"}`
	cit2 := `{"type":"web_search_result_location","url":"https://go.dev/blog","title":"Blog","encrypted_index":"EI2","cited_text":"blog"}`
	body := stcStart(`{"input_tokens":10,"output_tokens":0}`) +
		stcBlock(0, `{"type":"server_tool_use","id":"srvtoolu_1","name":"web_search","input":{}}`,
			stcJSONDelta(`{"query":"go `), stcJSONDelta(`1.30"}`)) +
		stcBlock(1, stcSearchResult) +
		stcBlock(2, `{"type":"text","text":"","citations":[]}`,
			`{"type":"citations_delta","citation":`+cit1+`}`, stcTextDelta("Go 1.30 "),
			`{"type":"citations_delta","citation":`+cit2+`}`, stcTextDelta("is out.")) +
		stcEnd("end_turn", `{"output_tokens":20,"server_tool_use":{"web_search_requests":1}}`)
	_, url := stcNew(t, stcSSE(body))
	var log stcLog
	reply, err := stcClient(0).Send(context.Background(), stcReq(url), log.add)
	if err != nil {
		t.Fatal(err)
	}
	var blocks []map[string]any
	if err := json.Unmarshal(reply.Content, &blocks); err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 3 {
		t.Fatalf("blocks %s", reply.Content)
	}
	if blocks[0]["type"] != "server_tool_use" || !reflect.DeepEqual(blocks[0]["input"], map[string]any{"query": "go 1.30"}) {
		t.Errorf("server_tool_use %v", blocks[0])
	}
	var wantResult map[string]any
	_ = json.Unmarshal([]byte(stcSearchResult), &wantResult)
	if !reflect.DeepEqual(blocks[1], wantResult) {
		t.Errorf("result %v", blocks[1])
	}
	if blocks[2]["text"] != "Go 1.30 is out." {
		t.Errorf("text %v", blocks[2]["text"])
	}
	cits, _ := blocks[2]["citations"].([]any)
	if len(cits) != 2 || cits[0].(map[string]any)["encrypted_index"] != "EI1" || cits[1].(map[string]any)["url"] != "https://go.dev/blog" {
		t.Errorf("citations %v", blocks[2]["citations"])
	}
	if reply.Usage.ServerToolUse.WebSearchRequests != 1 {
		t.Errorf("searches %+v", reply.Usage)
	}
	var started bool
	for _, ev := range log.events {
		if ev.Kind == StreamToolStart && ev.ToolName == "web_search" && ev.ToolID == "srvtoolu_1" {
			started = true
		}
	}
	if !started {
		t.Errorf("no tool start for search: %+v", log.events)
	}
}

// Текст без ссылок не получает поля citations.
func TestStreamTextWithoutCitations(t *testing.T) {
	_, url := stcNew(t, stcSSE(stcHello("hi")))
	reply, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(reply.Content) != `[{"text":"hi","type":"text"}]` {
		t.Errorf("content %s", reply.Content)
	}
}

// Неполный вход server_tool_use при max_tokens отбрасывается; pause_turn доходит до ответа.
func TestStreamWebSearchCutAndPause(t *testing.T) {
	cut := stcStart(`{"input_tokens":1,"output_tokens":0}`) +
		stcBlock(0, `{"type":"text","text":""}`, stcTextDelta("look")) +
		stcBlock(1, `{"type":"server_tool_use","id":"srvtoolu_2","name":"web_search","input":{}}`, stcJSONDelta(`{"query":"go`)) +
		stcEnd("max_tokens", `{"output_tokens":5}`)
	pause := stcStart(`{"input_tokens":1,"output_tokens":0}`) +
		stcBlock(0, `{"type":"server_tool_use","id":"srvtoolu_3","name":"web_search","input":{}}`, stcJSONDelta(`{"query":"go"}`)) +
		stcEnd("pause_turn", `{"output_tokens":5}`)
	_, url := stcNew(t, stcSSE(cut), stcSSE(pause))
	reply, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(reply.Content) != `[{"text":"look","type":"text"}]` {
		t.Errorf("cut content %s", reply.Content)
	}
	reply, err = stcClient(0).Send(context.Background(), stcReq(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	if reply.StopReason != "pause_turn" {
		t.Errorf("stop %q", reply.StopReason)
	}
}
