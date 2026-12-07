package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/store"
)

// Зонд: база v1 с несколькими строками читается без миграции (все — cli, одна ячейка),
// после записи native строки старых прогонов остаются в ячейке cli, а новая — отдельно.
func TestProbeV1ManyRowsThenUpsert(t *testing.T) {
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "j.db")
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	ddl := `CREATE TABLE runs (
		run_id TEXT PRIMARY KEY, task_id TEXT NOT NULL, repo TEXT NOT NULL, class TEXT NOT NULL,
		entry_mode TEXT NOT NULL, slider TEXT NOT NULL, workflow TEXT NOT NULL, local_model TEXT NOT NULL,
		jobs INTEGER NOT NULL, gate_mode TEXT NOT NULL, candidates_total INTEGER NOT NULL,
		candidates_green INTEGER NOT NULL, used_test_author INTEGER NOT NULL, probes_total INTEGER NOT NULL,
		probes_passed INTEGER NOT NULL, judge_verdict TEXT NOT NULL, judge_rejected_green INTEGER NOT NULL,
		used_repair INTEGER NOT NULL, used_escalate INTEGER NOT NULL, final_status TEXT NOT NULL,
		local_in_tokens INTEGER NOT NULL, local_out_tokens INTEGER NOT NULL, paid_calls INTEGER NOT NULL,
		wall_sec REAL NOT NULL, started_at TEXT NOT NULL, updated_at TEXT NOT NULL);`
	if _, err := db.Exec(ddl); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"r1", "r2", "r3"} {
		if _, err := db.Exec(`INSERT INTO runs VALUES (?,?,'/repo','bugfix','run','balanced','best_of_n','M',3,'red_green',2,1,0,0,0,'winner',0,0,0,'READY_FOR_REVIEW',1,2,0,1.5,
			'2026-12-07T10:00:00.000000000Z','2026-12-07T10:00:00.000000000Z')`, id, "t"+id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("PRAGMA user_version = 1"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	j := store.New(p)
	cs, err := j.Stats(ctx, "/repo", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].Executor != "cli" || cs[0].N != 3 {
		t.Fatalf("v1: %+v", cs)
	}
	if err := j.Upsert(ctx, store.Entry{RunID: "n1", Repo: "/repo", Class: "bugfix", Workflow: "best_of_n",
		LocalModel: "M", Executor: "native", FinalStatus: "READY_FOR_REVIEW"}); err != nil {
		t.Fatal(err)
	}
	cs, err = j.Stats(ctx, "/repo", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 || cs[0].Executor != "cli" || cs[0].N != 3 || cs[1].Executor != "native" || cs[1].N != 1 {
		t.Fatalf("после записи: %+v", cs)
	}
}
