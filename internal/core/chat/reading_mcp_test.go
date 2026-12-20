package chat_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
)

func TestReadingMCPSequence(t *testing.T) {
	t.Parallel()
	// Номер как у настоящего codex: вызов с другой приставкой ждал бы конца ответа.
	codexID := func(i int) string { return "exec-" + prdID(i) }
	var claude []fakeCall
	var codex []codextest.AppCall
	for i := 1; i <= 9; i++ {
		input := `{"path":"a.txt"}`
		if i == 4 {
			input = `{"path":"missing.txt"}`
		}
		claude = append(claude, call(prdID(i), "read_file", input))
		codex = append(codex, cxCall(codexID(i), "read_file", input))
	}
	check := func(t *testing.T, i int, s string) {
		t.Helper()
		if strings.HasSuffix(s, "\n\n"+prdNote) != (i == 4 || i == 8) {
			t.Errorf("call %d: %q", i, s)
		}
	}
	t.Run("Claude", func(t *testing.T) {
		t.Parallel()
		c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("Reading.", claude...), step("Done.")}}}, nil)
		c.write("a.txt", "alpha")
		c.send(c.id, "Read")
		c.ended(c.id, 1)
		for i := 1; i <= 9; i++ {
			r, ok := c.result(prdID(i))
			if !ok || r.IsError != (i == 4) {
				t.Fatalf("call %d: %+v", i, r)
			}
			check(t, i, r.Result)
		}
		if u := c.open(c.id).Usage; u.PaidReads != 9 {
			t.Fatal(u)
		}
	})
	t.Run("Codex", func(t *testing.T) {
		t.Parallel()
		c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(codextest.Reply{Calls: codex}, codextest.Reply{Text: "Done."})}}, fakeScript{}, nil)
		c.write("a.txt", "alpha")
		c.send(c.id, "Read")
		// Codex может ждать записи каждого вызова отдельно.
		for i := range codex {
			c.wait(c.id, i+1, "результат", func(ev chat.Event) bool {
				return ev.Kind == chat.EventMessage && ev.Message.Role == "user" && strings.Contains(string(ev.Message.Content), `"tool_result"`)
			})
		}
		c.ended(c.id, 1)
		ans := codextest.Answers(c.log)
		for i := 1; i <= 9; i++ {
			a, ok := ans[codexID(i)]
			if !ok {
				t.Fatal(i)
			}
			check(t, i, a.Text)
		}
		if u := c.open(c.id).Usage; u.PaidReads != 9 {
			t.Fatal(u)
		}
	})
}
