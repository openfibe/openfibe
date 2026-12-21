package native

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/timing"
)

func TestStreamTimings(t *testing.T) {
	s, url := stcNew(t, stcStatus(503, "busy"), stcSSE(stcHello("ok")))
	ctx, r := timing.New(context.Background(), nil, nil)
	if _, err := stcClient(1).Send(ctx, stcReq(url), nil); err != nil {
		t.Fatal(err)
	}
	r.Close()
	a := r.Snapshot().Actors[0]
	if s.count() != 2 || a.LastRequest == nil || a.LastResponse == nil || len(a.Active) != 0 {
		t.Fatal(a)
	}
	for _, phase := range []string{"retry", "first_data", "request"} {
		if _, ok := a.TotalMS[phase]; !ok {
			t.Fatal(a)
		}
	}
}
