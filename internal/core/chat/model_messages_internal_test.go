package chat

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func mmMsg(role, content string) history.Message {
	return history.Message{Role: role, Content: json.RawMessage(content), Model: "gpt"}
}

func mmText(role, text string) history.Message {
	return mmMsg(role, `[{"type":"text","text":"`+text+`"}]`)
}

func mmCall(id string) history.Message {
	return mmMsg("assistant", `[{"type":"tool_use","id":"`+id+`","name":"read_file","input":{}}]`)
}

func mmResult(id, text string) history.Message {
	return mmMsg("user", string(resultContent(id, text, false)))
}

// mmSent — запрос к модели: роль, номера вызовов, тексты и «вызов=результат».
func mmSent(t *testing.T, msgs ...history.Message) []string {
	t.Helper()
	got, err := modelMessages(msgs, "gpt")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range got {
		var blocks []struct {
			Type, ID, Text string
			ToolUseID      string `json:"tool_use_id"`
			Content        string
		}
		if err := json.Unmarshal(m.Content, &blocks); err != nil {
			t.Fatal(err)
		}
		s := m.Role
		for _, b := range blocks {
			s += " " + b.ID + b.Text
			if b.Content == interruptedText {
				b.Content = "interrupted"
			}
			if b.Type == "tool_result" {
				s += b.ToolUseID + "=" + b.Content
			}
		}
		out = append(out, s)
	}
	return out
}

// При одновременных вызовах внешней программы результаты приходят вперемешку с её
// ответами, бывают повторными и чужими. Модель по API принимает только пары «вызов —
// результат» в соседних сообщениях (codex-subscription 4.4).
func TestModelMessagesPairsResults(t *testing.T) {
	t.Parallel()
	got := mmSent(t, mmText("user", "go"),
		mmCall("a"), mmCall("b"), mmCall("lost"),
		mmResult("a", "A"),
		mmCall("c"),
		mmResult("b", "B"), mmResult("b", "B again"), mmResult("stranger", "S"), mmResult("c", "C"),
		mmText("assistant", "do"), mmResult("c", "C again"), mmText("assistant", "ne"))
	want := []string{"user go", "assistant a b lost", "user a=A b=B lost=interrupted", "assistant c", "user c=C", "assistant do ne"}
	if !slices.Equal(got, want) {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

// Серверу, который не шлёт номеров, fibe ставит call_0, call_1 заново в каждом ответе:
// незаконченный вызов не получает результат другого вызова с тем же номером.
func TestModelMessagesRepeatedIDs(t *testing.T) {
	t.Parallel()
	got := mmSent(t, mmText("user", "go"),
		mmCall("call_0"), mmResult("call_0", "old"),
		mmCall("call_0"), mmText("user", "stopped, go on"), // этот прерван
		mmCall("call_0"), mmResult("call_0", "new"))
	want := []string{"user go", "assistant call_0", "user call_0=old",
		"assistant call_0", "user call_0=interrupted stopped, go on",
		"assistant call_0", "user call_0=new"}
	if !slices.Equal(got, want) {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}
