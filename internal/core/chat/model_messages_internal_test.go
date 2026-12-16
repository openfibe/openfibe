package chat

import (
	"encoding/json"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// При одновременных вызовах внешней программы результаты приходят вперемешку с её
// ответами, бывают повторными и чужими. Модель по API принимает только пары «вызов —
// результат» в соседних сообщениях (codex-subscription 4.4).
func TestModelMessagesPairsResults(t *testing.T) {
	msg := func(role, content string) history.Message {
		return history.Message{Role: role, Content: json.RawMessage(content), Model: "gpt"}
	}
	call := func(id string) history.Message {
		return msg("assistant", `[{"type":"tool_use","id":"`+id+`","name":"read_file","input":{}}]`)
	}
	result := func(id, text string) history.Message { return msg("user", string(resultContent(id, text, false))) }
	got, err := modelMessages([]history.Message{
		msg("user", `[{"type":"text","text":"go"}]`),
		call("a"), call("b"), call("lost"),
		result("a", "A"),
		call("c"),
		result("b", "B"), result("b", "B again"), result("stranger", "S"), result("c", "C"),
		msg("assistant", `[{"type":"text","text":"do"}]`), result("c", "C again"), msg("assistant", `[{"type":"text","text":"ne"}]`),
	}, "gpt")
	if err != nil {
		t.Fatal(err)
	}
	type blk struct {
		Type, ID, Text string
		ToolUseID      string `json:"tool_use_id"`
		Content        json.RawMessage
	}
	var out []string
	for _, m := range got {
		var blocks []blk
		if err := json.Unmarshal(m.Content, &blocks); err != nil {
			t.Fatal(err)
		}
		s := m.Role
		for _, b := range blocks {
			s += " " + b.ID + b.Text
			if b.Type == "tool_result" {
				text := ""
				if json.Unmarshal(b.Content, &text) != nil {
					t.Fatalf("содержимое результата %s", b.Content)
				}
				if text == interruptedText {
					text = "interrupted"
				}
				s += b.ToolUseID + "=" + text
			}
		}
		out = append(out, s)
	}
	want := []string{"user go", "assistant a b lost", "user a=A b=B lost=interrupted", "assistant c", "user c=C", "assistant do ne"}
	if len(out) != len(want) {
		t.Fatalf("сообщения %q", out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Errorf("сообщение %d: %q, нужно %q", i, out[i], want[i])
		}
	}
}
