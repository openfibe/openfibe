package chat_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Инцидент 2026-12-17: остановленный прогон хранил только «context canceled» —
// по нему не отличить кнопку от закрытия приложения.
func TestChatSwarmStopKeepsCause(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtText("вижу итог")))
	e, _ := swmNew(t, st, false)
	swmGit(e)
	id := e.create()
	r := swmPropose(e, id, "почини")
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunRunning)
	e.must(e.svc.StopSwarm(ctx, id, r.ID))
	got := swmWaitRun(e, id, r.ID, history.RunInterrupted)
	const want = "run interrupted: the swarm run was stopped by the user"
	if got.Error != want {
		t.Fatalf("причина остановки: %q", got.Error)
	}
	e.ended(id, 1)
	last := st.all()[0].last()
	if !strings.Contains(last, fmt.Sprintf("Swarm run %d was interrupted", r.ID)) || !strings.Contains(last, want) {
		t.Errorf("итог модели без причины: %s", last)
	}
}
