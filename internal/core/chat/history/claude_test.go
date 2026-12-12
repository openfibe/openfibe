package history_test

import (
	"context"
	"database/sql"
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
	l := history.ClaudeLink{SessionID: x.ID, ClaudeID: "c-1", Model: "claude-sonnet", Prompt: "h1", Synced: 4}
	if err := s.SetClaudeLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	l.Synced, l.ClaudeID = 9, "c-2"
	if err := s.SetClaudeLink(ctx, l); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.ClaudeLink(ctx, x.ID)
	if err != nil || !ok || got.ClaudeID != "c-2" || got.Synced != 9 || got.Model != "claude-sonnet" || got.Prompt != "h1" {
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
	if _, err := db.Exec("DROP TABLE claude_links; PRAGMA user_version = 5"); err != nil {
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
