package chat_test

import (
	"context"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// «Режим у Claude»: команда не из списка через сервер инструментов fibe —
// без карточки в Allow all и отказ без карточки в Deny.
func TestClaudePermissions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("", call("t1", "terminal", `{"command":"echo one >> log; true"}`)), step("Done.")},
		{step("", call("t2", "terminal", `{"command":"echo two >> log; true"}`)), step("Refused.")},
	}}, nil)
	c.must(c.svc.SetPermissions(ctx, c.id, chat.PermAllow))
	c.send(c.id, "работай")
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	c.must(c.svc.SetPermissions(ctx, c.id, chat.PermDeny))
	c.send(c.id, "ещё")
	if got := c.ended(c.id, 2); got.State != history.TurnDone {
		t.Fatalf("второй ход: %+v", got)
	}
	wfNoCards(t, c.chtEnv, c.id)
	if got := c.read("log"); got != "one\n" {
		t.Errorf("исполнено: %q", got)
	}
	if r, ok := c.result("t2"); !ok || !r.IsError || !strings.Contains(r.Result, "Deny") {
		t.Errorf("отказ: %+v", r)
	}
}
