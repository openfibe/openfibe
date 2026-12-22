package history_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func TestFollowUpgrade(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "chat.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{Repo: "/repo"})
	r, err := s.AddRun(ctx, history.Run{SessionID: x.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("ALTER TABLE sessions DROP COLUMN follow; ALTER TABLE runs DROP COLUMN applied; ALTER TABLE runs DROP COLUMN result_sha; DROP TABLE transfers; DROP TABLE cleanup; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version=17"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	r, err = s.GetRun(ctx, x.ID, r.ID)
	if err != nil || r.Applied || r.ResultSHA != "" || r.ExecutionError {
		t.Fatal(r, err)
	}
	if err = s.SaveFollow(ctx, x.ID, history.Follow{State: "active", Spent: 3, Closed: 2, Total: 7}); err != nil {
		t.Fatal(err)
	}
	items, err := s.Sessions(ctx, x.Repo, "")
	if err != nil || len(items) != 1 || items[0].Carry == nil || *items[0].Carry != (history.CarryProgress{State: "active", Closed: 2, Total: 7, NeedsDecision: true}) {
		t.Fatal(items, err)
	}
	y, err := s.ForkSession(ctx, x.ID, 1<<40, history.Session{Repo: x.Repo})
	if err != nil {
		t.Fatal(err)
	}
	if f, err := s.Follow(ctx, y.ID); err != nil || f.State != "" {
		t.Fatal(f, err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE sessions SET follow='{' WHERE id=?", y.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if item, err := s.Session(ctx, y.ID); err != nil || item.Carry == nil || item.Carry.State != "unknown" {
		t.Fatal(item, err)
	}
	if f, err := s.Follow(ctx, x.ID); err != nil || f.State != "paused" || f.Code != "restarted" || f.Spent != 3 {
		t.Fatal(f, err)
	}
}
