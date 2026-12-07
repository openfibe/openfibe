package store

import (
	"database/sql"
	"os"
	"sync"
	"testing"
)

// add-journal-executor: колонка executor, схема v2, миграция v1.

// jeV1DDL — схема журнала версии 1 (до add-journal-executor).
const jeV1DDL = `CREATE TABLE runs (
	run_id TEXT PRIMARY KEY, task_id TEXT NOT NULL, repo TEXT NOT NULL, class TEXT NOT NULL,
	entry_mode TEXT NOT NULL, slider TEXT NOT NULL, workflow TEXT NOT NULL, local_model TEXT NOT NULL,
	jobs INTEGER NOT NULL, gate_mode TEXT NOT NULL, candidates_total INTEGER NOT NULL,
	candidates_green INTEGER NOT NULL, used_test_author INTEGER NOT NULL, probes_total INTEGER NOT NULL,
	probes_passed INTEGER NOT NULL, judge_verdict TEXT NOT NULL, judge_rejected_green INTEGER NOT NULL,
	used_repair INTEGER NOT NULL, used_escalate INTEGER NOT NULL, final_status TEXT NOT NULL,
	local_in_tokens INTEGER NOT NULL, local_out_tokens INTEGER NOT NULL, paid_calls INTEGER NOT NULL,
	wall_sec REAL NOT NULL, started_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX idx_runs_repo ON runs(repo);
INSERT INTO runs VALUES ('r1','t1','/repo','bugfix','run','balanced','best_of_n','M',3,'red_green',2,1,0,0,0,'winner',0,0,0,'READY_FOR_REVIEW',10,20,0,1.5,
	'2026-12-07T10:00:00.000000000Z','2026-12-07T10:00:00.000000000Z');
PRAGMA user_version = 1;`

// jeMakeV1 создаёт базу версии 1 со строкой r1.
func jeMakeV1(t *testing.T) string {
	t.Helper()
	path := tmpPath(t)
	if err := os.MkdirAll(dirOf(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(jeV1DDL); err != nil {
		t.Fatalf("создание базы v1: %v", err)
	}
	return path
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[:i]
		}
	}
	return "."
}

func jeUserVersion(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func jeByID(es []Entry) map[string]Entry {
	m := map[string]Entry{}
	for _, e := range es {
		m[e.RunID] = e
	}
	return m
}

func TestSchemaVersionTwo(t *testing.T) {
	if SchemaVersion != 2 {
		t.Fatalf("SchemaVersion = %d, ожидали 2", SchemaVersion)
	}
}

func TestExecutorRoundTrip(t *testing.T) {
	j := New(tmpPath(t))
	a := sampleEntry("a", "/repo")
	a.Executor = "native"
	b := sampleEntry("b", "/repo")
	mustUpsert(t, j, a)
	mustUpsert(t, j, b)
	got := jeByID(mustEntries(t, j, ""))
	if got["a"].Executor != "native" || got["b"].Executor != "cli" {
		t.Fatalf("executor: a=%q b=%q", got["a"].Executor, got["b"].Executor)
	}
	if v := jeUserVersion(t, j.Path()); v != 2 {
		t.Fatalf("версия новой базы %d", v)
	}
}

func TestMigrateV1OnWrite(t *testing.T) {
	path := jeMakeV1(t)
	j := New(path)
	r2 := sampleEntry("r2", "/repo")
	r2.Executor = "native"
	mustUpsert(t, j, r2)
	if v := jeUserVersion(t, path); v != 2 {
		t.Fatalf("версия после записи %d", v)
	}
	got := jeByID(mustEntries(t, j, ""))
	if len(got) != 2 || got["r1"].Executor != "cli" || got["r2"].Executor != "native" {
		t.Fatalf("строки после миграции: %+v", got)
	}
	if got["r1"].LocalModel != "M" || got["r1"].CandidatesTotal != 2 {
		t.Fatalf("строка r1 потеряла поля: %+v", got["r1"])
	}
}

func TestReadV1Unchanged(t *testing.T) {
	path := jeMakeV1(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	j := New(path)
	es := mustEntries(t, j, "")
	if len(es) != 1 || es[0].Executor != "cli" {
		t.Fatalf("чтение v1: %+v", es)
	}
	cs := mustStats(t, j, "", 1)
	if len(cs) != 1 || cs[0].Executor != "cli" {
		t.Fatalf("сводка v1: %+v", cs)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("чтение изменило базу v1")
	}
	for _, s := range []string{"-wal", "-shm"} {
		assertNoFile(t, path+s)
	}
}

func TestStatsSplitByExecutor(t *testing.T) {
	j := New(tmpPath(t))
	a := cellEntry("a", "/repo", "bugfix", "M", "READY_FOR_REVIEW")
	a.Executor = "native"
	b := cellEntry("b", "/repo", "bugfix", "M", "READY_FOR_REVIEW")
	b.Executor = "cli"
	mustUpsert(t, j, a)
	mustUpsert(t, j, b)
	cs := mustStats(t, j, "", 1)
	if len(cs) != 2 || cs[0].Executor != "cli" || cs[1].Executor != "native" || cs[0].N != 1 || cs[1].N != 1 {
		t.Fatalf("ячейки по исполнителю: %+v", cs)
	}
}

func TestMigrateV1Concurrent(t *testing.T) {
	path := jeMakeV1(t)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, id := range []string{"a", "b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if err := New(path).Upsert(ctx, sampleEntry(id, "/repo")); err != nil {
				errs <- err
			}
		}(id)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("одновременная запись в базу v1: %v", err)
	}
	if v := jeUserVersion(t, path); v != 2 {
		t.Fatalf("версия %d", v)
	}
	got := jeByID(mustEntries(t, New(path), ""))
	if len(got) != 3 || got["r1"].Executor != "cli" {
		t.Fatalf("строки: %+v", got)
	}
}
