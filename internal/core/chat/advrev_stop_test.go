package chat_test

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/run"
)

// Сценарий «Остановка во время ревью» (advisory-reviewers): отчёт готов — прогон
// закончен, а не прерван.
func TestAdvRevStopDuringReview(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	id := e.create()
	g.set(func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		<-ctx.Done()
		return swmReady(ctx, spec)
	})
	r := swmPropose(e, id, "задача")
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunRunning)
	e.must(e.svc.StopSwarm(ctx, id, r.ID))
	got := swmWaitRun(e, id, r.ID, history.RunFinished)
	if got.Status != string(run.StatusReadyForReview) || got.Error != "" || got.PaidCalls != 3 {
		t.Fatalf("итог: %+v", got)
	}
}
