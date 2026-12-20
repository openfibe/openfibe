package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func TestSessionPage(t *testing.T) {
	t.Parallel()
	var ms []history.Message
	for i := range 60 {
		ms = append(ms, history.Message{Role: "assistant", Content: mustJSON([]map[string]any{{"type": "thinking", "thinking": "hidden"}, {"type": "text", "text": strings.Repeat("x", i+1)}})})
	}
	for _, c := range []struct {
		off, limit, count int
		more              bool
	}{{0, 0, 20, true}, {0, 80, 50, true}, {50, 0, 10, false}} {
		b, e := sessionPage(ms, c.off, c.limit)
		var p struct {
			Messages []struct{ Text string }
			More     bool
		}
		if e != nil || json.Unmarshal(b, &p) != nil || len(p.Messages) != c.count || p.More != c.more || len(p.Messages[0].Text) != c.off+1 || strings.Contains(string(b), "hidden") {
			t.Fatal(string(b), e)
		}
	}
	for i := range ms {
		ms[i].Content = mustJSON(strings.Repeat("я", 3000))
	}
	b, e := sessionPage(ms, 0, 0)
	if e != nil || len([]rune(string(b))) > 16000 || strings.Contains(string(b), strings.Repeat("я", 2001)) || !strings.Contains(string(b), `"more":true`) {
		t.Fatal(e)
	}
}
