package store_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/store"
)

// Зонд: повторная запись того же RunID сохраняет started_at и заменяет остальное;
// Entries отдаёт строки в порядке started_at, run_id и фильтрует по repo.
func TestProbeUpsertKeepsStartedAtAndOrders(t *testing.T) {
	ctx := context.Background()
	j := store.New(filepath.Join(t.TempDir(), "sub", "j.db"))
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	a := store.Entry{RunID: "b", Repo: "/r1", StartedAt: t0, FinalStatus: "A", WallSec: 1.5}
	c := store.Entry{RunID: "a", Repo: "/r1", StartedAt: t0}
	d := store.Entry{RunID: "z", Repo: "/r2", StartedAt: t0.Add(-time.Hour)}
	for _, e := range []store.Entry{a, c, d} {
		if err := j.Upsert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	a2 := a
	a2.StartedAt = t0.Add(time.Hour)
	a2.FinalStatus = "B"
	if err := j.Upsert(ctx, a2); err != nil {
		t.Fatal(err)
	}
	all, err := j.Entries(ctx, "")
	if err != nil || len(all) != 3 {
		t.Fatalf("ожидали 3 строки, %v %v", len(all), err)
	}
	if all[0].RunID != "z" || all[1].RunID != "a" || all[2].RunID != "b" {
		t.Fatalf("порядок: %s %s %s", all[0].RunID, all[1].RunID, all[2].RunID)
	}
	if !all[2].StartedAt.Equal(t0) || all[2].FinalStatus != "B" {
		t.Fatalf("started_at должен сохраниться, статус обновиться: %+v", all[2])
	}
	if all[2].UpdatedAt.IsZero() {
		t.Fatal("updated_at не выставлен")
	}
	r1, _ := j.Entries(ctx, "/r1")
	if len(r1) != 2 {
		t.Fatalf("фильтр по repo: %d", len(r1))
	}
	if fi, err := os.Stat(j.Path()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("права файла: %v %v", fi, err)
	}
}

// Зонд: пустой путь — ошибка; чтение без файла не создаёт его.
func TestProbeEmptyPathAndMissingFile(t *testing.T) {
	ctx := context.Background()
	if err := store.New("").Upsert(ctx, store.Entry{RunID: "x"}); err == nil {
		t.Fatal("пустой путь должен быть ошибкой")
	}
	p := filepath.Join(t.TempDir(), "none.db")
	j := store.New(p)
	if es, err := j.Entries(ctx, ""); es != nil || err != nil {
		t.Fatalf("%v %v", es, err)
	}
	if cs, err := j.Stats(ctx, "", 1); cs != nil || err != nil {
		t.Fatalf("%v %v", cs, err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("файл не должен создаваться: %v", err)
	}
}
