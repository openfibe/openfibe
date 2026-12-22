package history_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func hstAgent(t *testing.T, s *history.Store, id string, turn int, title string) history.Agent {
	t.Helper()
	a, err := s.AddAgent(context.Background(), history.Agent{SessionID: id, Turn: turn, Role: "explore", Title: title,
		Prompt: "найди " + title, Model: "local", Window: 100})
	if err != nil {
		t.Fatalf("AddAgent(%s): %v", title, err)
	}
	return a
}

func TestAgentsLifecycle(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	id := hstSession(t, s, history.Session{}).ID
	turn := hstTurn(t, s, id)
	a, b := hstAgent(t, s, id, turn, "А"), hstAgent(t, s, id, turn, "Б")
	if a.ID == 0 || a.State != history.TurnRunning || a.StartedAt.IsZero() || !a.EndedAt.IsZero() {
		t.Errorf("начало: %+v", a)
	}
	if raw, err := s.AgentTranscript(ctx, id, a.ID); err != nil || len(raw) != 0 {
		t.Errorf("транскрипт работающего: %q, %v", raw, err)
	}
	b.State, b.Result, b.ContextUsed, b.Window, b.InputTokens, b.OutputTokens = history.TurnDone, "ответ", 60, 200, 50, 10
	b, err := s.FinishAgent(ctx, b, json.RawMessage(`["диалог"]`))
	if err != nil || b.EndedAt.IsZero() {
		t.Fatalf("FinishAgent: %+v, %v", b, err)
	}
	got, err := s.Agents(ctx, id)
	if err != nil || len(got) != 2 || got[0] != a || got[1] != b {
		t.Errorf("агенты: %+v, %v", got, err)
	}
	if raw, err := s.AgentTranscript(ctx, id, b.ID); err != nil || string(raw) != `["диалог"]` {
		t.Errorf("транскрипт: %q, %v", raw, err)
	}
	// Законченного второй раз не заканчивают; чужой диалог агента не видит.
	if _, err := s.FinishAgent(ctx, b, nil); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("второй FinishAgent: %v", err)
	}
	other := hstSession(t, s, history.Session{}).ID
	stolen := a
	stolen.SessionID = other
	if _, err := s.FinishAgent(ctx, stolen, nil); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("FinishAgent чужого: %v", err)
	}
	if _, err := s.AgentTranscript(ctx, other, b.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("чужой транскрипт: %v", err)
	}
	if _, err := s.AddAgent(ctx, history.Agent{SessionID: id, Turn: turn + 1}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("агент неизвестного хода: %v", err)
	}
	if err := s.DeleteSession(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Agents(ctx, id); err != nil || len(got) != 0 {
		t.Errorf("после удаления диалога: %+v, %v", got, err)
	}
}

// Агент не переживает приложение, даже если его ход ждёт ответа человека.
func TestRecoverInterruptsAgents(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	id := hstSession(t, s, history.Session{}).ID
	turn := hstTurn(t, s, id)
	done, live := hstAgent(t, s, id, turn, "А"), hstAgent(t, s, id, turn, "Б")
	done.State = history.TurnDone
	done, err := s.FinishAgent(ctx, done, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPending(ctx, history.Pending{SessionID: id, Turn: turn, Kind: history.PendingQuestion, Payload: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Recover(ctx); err != nil || n != 0 {
		t.Fatalf("Recover: %d, %v", n, err)
	}
	got, err := s.Agents(ctx, id)
	if err != nil || len(got) != 2 || got[0] != done || got[1].ID != live.ID || got[1].State != history.TurnInterrupted || got[1].EndedAt.IsZero() {
		t.Errorf("агенты: %+v, %v", got, err)
	}
}

// Файл первой версии дополняется, диалоги остаются.
func TestSchemaOneGetsAgents(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	id := hstSession(t, s, history.Session{Title: "прежний"}).ID
	turn := hstTurn(t, s, id)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("ALTER TABLE sessions DROP COLUMN permissions; DROP TABLE claude_links; ALTER TABLE turns DROP COLUMN model; ALTER TABLE turns DROP COLUMN paid; ALTER TABLE compactions DROP COLUMN model; ALTER TABLE compactions DROP COLUMN paid; ALTER TABLE compactions DROP COLUMN manual; ALTER TABLE compactions DROP COLUMN input_tokens; ALTER TABLE compactions DROP COLUMN output_tokens; DROP TABLE ui_state; DROP TABLE runs; DROP TABLE agents; DROP TABLE actions; DROP TABLE reverts; ALTER TABLE messages DROP COLUMN reverted_by; ALTER TABLE compactions DROP COLUMN reverted_by; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 1"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	if x, err := s.Session(ctx, id); err != nil || x.Title != "прежний" {
		t.Errorf("диалог: %+v, %v", x, err)
	}
	hstAgent(t, s, id, turn, "А")
	if got, err := s.Agents(ctx, id); err != nil || len(got) != 1 {
		t.Errorf("агенты: %+v, %v", got, err)
	}
}
