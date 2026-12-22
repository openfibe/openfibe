package history_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Сценарии chat-sessions (chat-images): картинки в истории.

func TestImagesStored(t *testing.T) {
	ctx := context.Background()
	s := hstOpen(t, filepath.Join(t.TempDir(), "sessions.db"))
	x := hstSession(t, s, history.Session{Title: "img"})
	data := []byte("\x89PNG fake")
	id, err := s.PutImage(ctx, x.ID, "image/png", data)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if id != hex.EncodeToString(sum[:]) {
		t.Fatalf("id %s", id)
	}
	again, err := s.PutImage(ctx, x.ID, "image/png", data)
	if err != nil || again != id {
		t.Fatalf("repeat: %s %v", again, err)
	}
	mt, got, err := s.Image(ctx, x.ID, id)
	if err != nil || mt != "image/png" || !bytes.Equal(got, data) {
		t.Fatalf("image %s %q %v", mt, got, err)
	}
	// Картинка другого диалога по той же ссылке не выдаётся.
	y := hstSession(t, s, history.Session{Title: "other"})
	if _, _, err := s.Image(ctx, y.ID, id); !errors.Is(err, history.ErrNotFound) {
		t.Fatalf("other session: %v", err)
	}
	// Удаление диалога удаляет его картинки.
	if err := s.DeleteSession(ctx, x.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Image(ctx, x.ID, id); !errors.Is(err, history.ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestImagesMigrateFromV6(t *testing.T) {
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
	if _, err := db.Exec("ALTER TABLE sessions DROP COLUMN permissions; DROP TABLE images; ALTER TABLE runs DROP COLUMN toolchain; ALTER TABLE runs DROP COLUMN trial; ALTER TABLE runs DROP COLUMN usage; ALTER TABLE runs DROP COLUMN from_model; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 6"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	if _, err := s.PutImage(context.Background(), x.ID, "image/png", []byte("x")); err != nil {
		t.Fatal(err)
	}
}

// Ответвление диалога несёт его картинки и переживает удаление исходного.
func TestImagesForked(t *testing.T) {
	ctx := context.Background()
	s := hstOpen(t, filepath.Join(t.TempDir(), "sessions.db"))
	x := hstSession(t, s, history.Session{Title: "img"})
	data := []byte("\x89PNG fake")
	id, err := s.PutImage(ctx, x.ID, "image/png", data)
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.ForkSession(ctx, x.ID, 1<<40, history.Session{Repo: x.Repo})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, x.ID); err != nil {
		t.Fatal(err)
	}
	mt, got, err := s.Image(ctx, f.ID, id)
	if err != nil || mt != "image/png" || !bytes.Equal(got, data) {
		t.Fatalf("forked image %s %q %v", mt, got, err)
	}
}
