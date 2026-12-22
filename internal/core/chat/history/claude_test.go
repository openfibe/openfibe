package history_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// add-gui 6.3: диалог помнит свою сессию claude и докуда она знает диалог.
func TestClaudeLink(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	x := hstSession(t, s, history.Session{Title: "c"})
	if _, ok, err := s.ClaudeLink(ctx, x.ID); err != nil || ok {
		t.Fatalf("link of a new chat: %v, %v", ok, err)
	}
	l := history.ClaudeLink{SessionID: x.ID, ClaudeID: "c-1", Model: "claude-sonnet", Prompt: "h1", Synced: 4, Reverts: 2}
	if err := s.SetClaudeLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	l.Synced, l.ClaudeID = 9, "c-2"
	if err := s.SetClaudeLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.ClaudeLink(ctx, x.ID)
	if err != nil || !ok || got.ClaudeID != "c-2" || got.Synced != 9 || got.Model != "claude-sonnet" || got.Prompt != "h1" || got.Reverts != 2 {
		t.Fatalf("link %+v, %v, %v", got, ok, err)
	}
	if err := s.DropClaudeLink(ctx, x.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.ClaudeLink(ctx, x.ID); ok {
		t.Fatal("dropped link is still there")
	}
	// Связь уходит вместе с диалогом.
	if err := s.SetClaudeLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, x.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.ClaudeLink(ctx, x.ID); ok {
		t.Fatal("link outlived its chat")
	}
	if err := s.SetClaudeLink(ctx, history.ClaudeLink{SessionID: "nope", ClaudeID: "c"}); err == nil {
		t.Fatal("link of a missing chat was written")
	}
}

// Ответвление начинает свою сессию claude: связь не копируется.
func TestForkDoesNotCopyClaudeLink(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	x := hstSession(t, s, history.Session{Title: "c"})
	if err := s.SetClaudeLink(ctx, history.ClaudeLink{SessionID: x.ID, ClaudeID: "c-1", Synced: 1}); err != nil {
		t.Fatal(err)
	}
	f, err := s.ForkSession(ctx, x.ID, 1<<40, history.Session{Repo: x.Repo})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.ClaudeLink(ctx, f.ID); ok {
		t.Fatal("fork has the parent's claude session")
	}
}

func TestClaudeLinkMigratesFromV5(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{Title: "old"})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("ALTER TABLE sessions DROP COLUMN permissions; DROP TABLE claude_links; ALTER TABLE turns DROP COLUMN model; ALTER TABLE turns DROP COLUMN paid; ALTER TABLE compactions DROP COLUMN model; ALTER TABLE compactions DROP COLUMN paid; ALTER TABLE compactions DROP COLUMN manual; ALTER TABLE compactions DROP COLUMN input_tokens; ALTER TABLE compactions DROP COLUMN output_tokens; ALTER TABLE runs DROP COLUMN toolchain; ALTER TABLE runs DROP COLUMN trial; ALTER TABLE runs DROP COLUMN usage; ALTER TABLE runs DROP COLUMN from_model; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 5"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	if err := s.SetClaudeLink(context.Background(), history.ClaudeLink{SessionID: x.ID, ClaudeID: "c"}); err != nil {
		t.Fatal(err)
	}
}

// Ход помнит профиль и платность, сжатие — кто его сделал и сколько стоило (6.4).
func TestTurnAndCompactionAccounting(t *testing.T) {
	ctx := context.Background()
	s := hstOpen(t, filepath.Join(t.TempDir(), "sessions.db"))
	x := hstSession(t, s, history.Session{Title: "paid"})
	turn, err := s.StartTurn(ctx, x.ID, "opus", true)
	if err != nil {
		t.Fatal(err)
	}
	m := hstSay(t, s, x.ID, turn.Number, "user", `"hi"`)
	_, err = s.AddCompaction(ctx, history.Compaction{SessionID: x.ID, UpTo: m.ID, Content: json.RawMessage(`[]`),
		Model: "opus", Paid: true, Manual: true, InputTokens: 120, OutputTokens: 30})
	if err != nil {
		t.Fatal(err)
	}
	turns, err := s.Turns(ctx, x.ID)
	if err != nil || len(turns) != 1 || turns[0].Model != "opus" || !turns[0].Paid {
		t.Fatalf("ходы: %+v, %v", turns, err)
	}
	all, err := s.Compactions(ctx, x.ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("сжатия: %+v, %v", all, err)
	}
	if got := all[0]; got.Model != "opus" || !got.Paid || !got.Manual || got.InputTokens != 120 || got.OutputTokens != 30 {
		t.Errorf("сжатие: %+v", got)
	}
	f, err := s.ForkSession(ctx, x.ID, 1<<40, history.Session{Repo: x.Repo})
	if err != nil {
		t.Fatal(err)
	}
	if turns, err := s.Turns(ctx, f.ID); err != nil || len(turns) != 1 || turns[0].Model != "opus" || !turns[0].Paid {
		t.Errorf("ходы ответвления: %+v, %v", turns, err)
	}
}
