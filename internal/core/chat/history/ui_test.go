package history_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	_ "modernc.org/sqlite"
)

// add-gui 4.3: состояние окна (вкладки, недавние проекты, вид) — по ключу.

func TestUIState(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	got, err := s.UI(ctx, "tabs")
	if err != nil || got != nil {
		t.Fatalf("пустое состояние: %s, %v", got, err)
	}
	if err := s.SetUI(ctx, "tabs", json.RawMessage(`{"open":["a","b"],"active":"b"}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUI(ctx, "recent", json.RawMessage(`["/x"]`)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUI(ctx, "tabs", json.RawMessage(`{"open":["b"],"active":"b"}`)); err != nil {
		t.Fatal(err)
	}
	if got, err = s.UI(ctx, "tabs"); err != nil || string(got) != `{"open":["b"],"active":"b"}` {
		t.Fatalf("tabs = %s, %v", got, err)
	}
	if got, err = s.UI(ctx, "recent"); err != nil || string(got) != `["/x"]` {
		t.Fatalf("recent = %s, %v", got, err)
	}
	// Неверный JSON не записывается, прежнее значение на месте.
	if err := s.SetUI(ctx, "tabs", json.RawMessage(`{"open":`)); err == nil {
		t.Fatal("неверный JSON записан")
	}
	if got, _ = s.UI(ctx, "tabs"); string(got) != `{"open":["b"],"active":"b"}` {
		t.Fatalf("после отказа tabs = %s", got)
	}
}

// База версии 4 (до ui_state) открывается: диалоги на месте, состояние окна пишется.
func TestUIStateMigratesFromV4(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{Title: "старый"})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("ALTER TABLE sessions DROP COLUMN permissions; DROP TABLE claude_links; ALTER TABLE turns DROP COLUMN model; ALTER TABLE turns DROP COLUMN paid; ALTER TABLE compactions DROP COLUMN model; ALTER TABLE compactions DROP COLUMN paid; ALTER TABLE compactions DROP COLUMN manual; ALTER TABLE compactions DROP COLUMN input_tokens; ALTER TABLE compactions DROP COLUMN output_tokens; DROP TABLE ui_state; ALTER TABLE actions DROP COLUMN tool_id; ALTER TABLE runs DROP COLUMN toolchain; ALTER TABLE runs DROP COLUMN trial; ALTER TABLE runs DROP COLUMN usage; ALTER TABLE runs DROP COLUMN from_model; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 4"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	if got := hstGet(t, s, x.ID); got.Title != "старый" {
		t.Fatalf("диалог после перехода: %+v", got)
	}
	if err := s.SetUI(ctx, "theme", json.RawMessage(`"dark"`)); err != nil {
		t.Fatal(err)
	}
	if history.SchemaVersion != 21 {
		t.Fatalf("SchemaVersion = %d", history.SchemaVersion)
	}
}

func TestTrustedOpenSpecIsNotAnEditablePreference(t *testing.T) {
	s := hstStore(t)
	want := history.CLITrust{Digest: "one", Path: "/opt/openspec"}
	if err := s.SaveCLITrust(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUI(t.Context(), "openfibe.archive.installation", json.RawMessage(`{}`)); err == nil {
		t.Fatal("generic override")
	}
	got, err := s.TrustedCLI(t.Context())
	if err != nil || got == nil || *got != want {
		t.Fatal(got, err)
	}
}
