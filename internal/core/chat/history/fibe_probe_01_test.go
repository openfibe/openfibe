package history_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Порядок по числовому id при двузначных id, все состояния сохраняются.
func TestProbeAllRunsNumericOrder(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{Repo: "/pa"})
	b := hstSession(t, s, history.Session{Repo: "/pb"})
	var ids []int64
	for i := 0; i < 12; i++ {
		sid := a.ID
		if i%3 == 0 {
			sid = b.ID
		}
		r, err := s.AddRun(ctx, history.Run{SessionID: sid, Task: fmt.Sprint("t", i), Slider: "cheap"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	got, err := s.AllRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 12 {
		t.Fatalf("got %d runs, want 12", len(got))
	}
	for i, r := range got {
		if r.ID != ids[i] {
			t.Fatalf("run %d id = %d, want %d", i, r.ID, ids[i])
		}
		wantSID := a.ID
		if i%3 == 0 {
			wantSID = b.ID
		}
		if r.SessionID != wantSID {
			t.Errorf("run %d session = %s, want %s", i, r.SessionID, wantSID)
		}
	}
}
