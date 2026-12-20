package chat_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Уже отклонённый прогон: stop_swarm возвращает ошибку, карточки нет.
func TestProbeStopSwarmRejectedRun(t *testing.T) {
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
	e.must(e.svc.RejectSwarm(ctx, id, x.ID, ""))
	n = x.ID
	e.send(id, "stop")
	e.ended(id, 1)
	if len(e.open(id).Pending) != 0 {
		t.Fatal("unexpected card for rejected run")
	}
	if !strings.Contains(e.transcript(id), fmt.Sprintf("run %d is not active or proposed", n)) {
		t.Fatalf("no state error:\n%s", e.transcript(id))
	}
	if got := stopSwarmRun(t, e, id, n); got.State != history.RunRejected {
		t.Fatalf("state %s", got.State)
	}
}
