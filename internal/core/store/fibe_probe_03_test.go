package store_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/openfibe/openfibe/internal/core/store"
)

func mkDB(t *testing.T, version string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "j.db")
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE other(x); PRAGMA user_version = " + version); err != nil {
		t.Fatal(err)
	}
	return p
}

// Зонд: база новее известной — ErrSchemaTooNew на всех путях, файл не меняется, нет -wal/-shm.
func TestProbeSchemaTooNew(t *testing.T) {
	ctx := context.Background()
	p := mkDB(t, "5")
	before, _ := os.ReadFile(p)
	j := store.New(p)
	if err := j.Upsert(ctx, store.Entry{RunID: "x"}); !errors.Is(err, store.ErrSchemaTooNew) {
		t.Fatalf("Upsert: %v", err)
	}
	if _, err := j.Entries(ctx, ""); !errors.Is(err, store.ErrSchemaTooNew) {
		t.Fatalf("Entries: %v", err)
	}
	if _, err := j.Stats(ctx, "", 1); !errors.Is(err, store.ErrSchemaTooNew) {
		t.Fatalf("Stats: %v", err)
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Fatal("файл изменён")
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(p + s); err == nil {
			t.Fatalf("появился %s", s)
		}
	}
}

// Зонд: пустой существующий файл читается как пустой журнал; Upsert мигрирует его.
func TestProbeEmptyFileVersionZero(t *testing.T) {
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "e.db")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	j := store.New(p)
	if es, err := j.Entries(ctx, ""); es != nil || err != nil {
		t.Fatalf("%v %v", es, err)
	}
	if err := j.Upsert(ctx, store.Entry{RunID: "x", Repo: "/r"}); err != nil {
		t.Fatal(err)
	}
	if es, err := j.Entries(ctx, ""); err != nil || len(es) != 1 {
		t.Fatalf("%v %v", es, err)
	}
	if _, err := os.Stat(p + "-wal"); err == nil {
		t.Fatal("WAL не должен включаться")
	}
}
