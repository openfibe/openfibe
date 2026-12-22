package history_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func TestLocalUpgradeAndRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	db := hstOpen(t, path)
	x := hstSession(t, db, history.Session{Title: "old"})
	turn := hstTurn(t, db, x.ID)
	hstFinish(t, db, x.ID, turn, history.TurnDone)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	prev, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prev.Exec("DROP TABLE local_attempts; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version=18"); err != nil {
		t.Fatal(err)
	}
	if err := prev.Close(); err != nil {
		t.Fatal(err)
	}
	db = hstOpen(t, path)
	if rows, err := db.Turns(ctx, x.ID); err != nil || len(rows) != 1 || rows[0].Number != turn {
		t.Fatal(rows, err)
	}
	a := history.LocalAttempt{Turn: hstTurn(t, db, x.ID), State: "checking", Responses: 1, Incomplete: true}
	for range 2 {
		if err := db.SaveLocal(ctx, x.ID, a); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := db.Recover(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.LocalAttempts(ctx, x.ID)
	if err != nil || len(rows) != 1 || rows[0].State != "interrupted" || !rows[0].Incomplete || rows[0].Responses != 1 {
		t.Fatal(rows, err)
	}
}
