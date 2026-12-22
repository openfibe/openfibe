package history_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Режим разрешений диалога (chat-permissions): пусто — ask, значение
// сохраняется при создании, обновлении и в ответвлении.
func TestPermissionsStored(t *testing.T) {
	ctx := context.Background()
	s := hstOpen(t, filepath.Join(t.TempDir(), "sessions.db"))
	plain := hstSession(t, s, history.Session{Title: "plain"})
	if got, _ := s.Session(ctx, plain.ID); got.Permissions != "ask" {
		t.Errorf("по умолчанию %q", got.Permissions)
	}
	x := hstSession(t, s, history.Session{Title: "deny", Permissions: "deny"})
	if got, _ := s.Session(ctx, x.ID); got.Permissions != "deny" {
		t.Errorf("после создания %q", got.Permissions)
	}
	x.Permissions = "allow"
	if err := s.UpdateSession(ctx, x); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Session(ctx, x.ID); got.Permissions != "allow" {
		t.Errorf("после обновления %q", got.Permissions)
	}
	f, err := s.ForkSession(ctx, x.ID, 1<<40, history.Session{Repo: x.Repo, Permissions: "sandbox"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Session(ctx, f.ID); got.Permissions != "sandbox" {
		t.Errorf("ответвление %q", got.Permissions)
	}
}

// Диалог схемы 7 после миграции — ask.
func TestPermissionsMigrateFromV7(t *testing.T) {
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
	if _, err := db.Exec("ALTER TABLE sessions DROP COLUMN permissions; ALTER TABLE runs DROP COLUMN toolchain; ALTER TABLE runs DROP COLUMN trial; ALTER TABLE runs DROP COLUMN usage; ALTER TABLE runs DROP COLUMN from_model; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 7"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	if got, err := s.Session(context.Background(), x.ID); err != nil || got.Permissions != "ask" {
		t.Fatalf("после миграции %q %v", got.Permissions, err)
	}
}
