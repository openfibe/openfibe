package chat_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Свободный текст вместо варианта не отклоняет предложенный прогон.
func TestProbeStopSwarmProposedFreeText(t *testing.T) {
	t.Parallel()
	var n int64
	st := chtNewStand(t, func(i int, r chtRequest) chtReply {
		if i == 0 {
			return chtCalls(chtCall("q", "stop_swarm", fmt.Sprintf(`{"run_id":%d}`, n)))
		}
		return chtText("ok")
	})
	e, _ := swmNew(t, st, true)
	swmGit(e)
	id := e.create()
	ctx := context.Background()
	x := swmPropose(e, id, "keep")
	n = x.ID
	e.send(id, "stop")
	p := waitStopSwarmCard(t, e, id)
	e.must(e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "not now"}}))
	e.ended(id, 1)
	if got := stopSwarmRun(t, e, id, n); got.State != history.RunProposed {
		t.Fatalf("state %s", got.State)
	}
	tr := e.transcript(id)
	if !strings.Contains(tr, `"content":"the user declined: `) || strings.Contains(tr, `"content":"declined"`) {
		t.Fatalf("result:\n%s", tr)
	}
}
