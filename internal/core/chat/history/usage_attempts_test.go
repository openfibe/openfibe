package history_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func TestUsageRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	id := hstSession(t, s, history.Session{}).ID
	a := history.AttemptRecord{Key: "one", Owner: "turn-1", Role: "orchestrator", State: "sent", Observations: []byte(`[{"Usage":{"InputTokens":17}}]`), Gaps: []byte("null")}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if s.SaveAttempt(stopped, id, a) == nil {
		t.Fatal("expected cancelled write")
	}
	if rows, err := s.Attempts(ctx, id); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if err := s.SaveAttempt(ctx, id, a); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s = hstOpen(t, path)
		if _, err := s.Recover(ctx); err != nil {
			t.Fatal(err)
		}
		rows, err := s.Attempts(ctx, id)
		if err != nil || len(rows) != 1 || rows[0].State != "interrupted" || string(rows[0].Gaps) != `["interruption"]` || string(rows[0].Observations) != string(a.Observations) {
			t.Fatal(rows, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
