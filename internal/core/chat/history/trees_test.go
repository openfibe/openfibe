package history

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionTreeMigration(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	file := filepath.Join(root, "history.db")
	s, err := Open(ctx, file, nil)
	if err != nil {
		t.Fatal(err)
	}
	x, err := s.CreateSession(ctx, Session{Repo: root, Title: "old"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("DROP TABLE session_trees; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version=11"); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, file, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	y, err := s.Session(ctx, x.ID)
	if err != nil || y.Title != "old" {
		t.Fatal(y, err)
	}
	a, err := s.ReserveTree(ctx, Tree{ID: x.ID, Path: filepath.Join(root, "unused")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReserveTree(ctx, a); err == nil {
		t.Fatal("duplicate owner")
	}
	other, err := s.CreateSession(ctx, Session{Repo: root})
	if err != nil {
		t.Fatal(err)
	}
	b := a
	b.ID = other.ID
	if _, err = s.ReserveTree(ctx, b); err == nil {
		t.Fatal("duplicate path")
	}
	a.State = "ready"
	saved, err := s.SaveTree(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveTree(ctx, a); err == nil {
		t.Fatal("stale update")
	}
	if err = s.DeleteSession(ctx, x.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Tree(ctx, x.ID); err != nil || got != saved {
		t.Fatal(got, err)
	}
	if _, err = os.Stat(a.Path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
