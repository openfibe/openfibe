package chat_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Прогон отклонили через RejectSwarm, пока карточка ждала: ответ «Decline»
// называет состояние rejected и не трогает прогон.
func TestProbeStopSwarmDeclineAfterRejected(t *testing.T) {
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
	x := swmPropose(e, id, "to reject")
	n = x.ID
	e.send(id, "stop")
	p := waitStopSwarmCard(t, e, id)
	e.must(e.svc.RejectSwarm(ctx, id, n, "manual reason"))
	e.must(e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Selected: []int{0}}}))
	e.ended(id, 1)
	got := stopSwarmRun(t, e, id, n)
	if got.State != history.RunRejected || got.Error != "manual reason" {
		t.Fatalf("run changed: %+v", got)
	}
	tr := e.transcript(id)
	if !strings.Contains(tr, "rejected") || strings.Contains(tr, `"content":"declined"`) {
		t.Fatalf("expected state error:\n%s", tr)
	}
}
