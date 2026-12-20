package chat_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// После отказа через инструмент прогон нельзя подтвердить, соседний
// предложенный прогон не затронут, Error пуст.
func TestProbeStopSwarmDeclineIsolated(t *testing.T) {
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
	a := swmPropose(e, id, "first")
	b := swmPropose(e, id, "second")
	n = a.ID
	e.send(id, "stop")
	p := waitStopSwarmCard(t, e, id)
	e.must(e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Selected: []int{0}}}))
	e.ended(id, 1)
	ra := stopSwarmRun(t, e, id, a.ID)
	if ra.State != history.RunRejected || ra.Error != "" {
		t.Fatalf("declined run: %+v", ra)
	}
	if rb := stopSwarmRun(t, e, id, b.ID); rb.State != history.RunProposed {
		t.Fatalf("neighbour run: %+v", rb)
	}
	if err := e.svc.ConfirmSwarm(ctx, id, a.ID); err == nil {
		t.Fatal("confirm of declined run succeeded")
	}
}
