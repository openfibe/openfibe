package history_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Старые ходы остаются без задачи.
func TestTasksMigrateFromV13(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{Title: "old"})
	turn := hstTurn(t, s, x.ID)
	hstFinish(t, s, x.ID, turn, history.TurnDone)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TABLE stage_attempts; DROP TABLE task_turns;
		DROP TABLE task_policies; DROP TABLE chat_tasks; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 13`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	turns, err := s.Turns(ctx, x.ID)
	if err != nil || len(turns) != 1 || turns[0].Number != turn || turns[0].State != history.TurnDone {
		t.Fatalf("ход после миграции: %+v, %v", turns, err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, rows int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != history.SchemaVersion {
		t.Fatalf("версия после миграции: %d, %v", version, err)
	}
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM chat_tasks) + (SELECT count(*) FROM task_policies)
		+ (SELECT count(*) FROM task_turns) + (SELECT count(*) FROM stage_attempts)`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("лишние записи: %d, %v", rows, err)
	}
}

// База защищает границы диалога даже при ошибке в запросе к журналу.
func TestTaskSchemaConstraints(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	a := hstSession(t, s, history.Session{})
	b := hstSession(t, s, history.Session{})
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	const add = "INSERT INTO chat_tasks(session_id,title,active,created_at) VALUES (?, 'test', 1, 'now')"
	res, err := db.Exec(add, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(add, a.ID); err == nil {
		t.Fatal("две активные задачи одного диалога")
	}
	const policy = "INSERT INTO task_policies(session_id,task_id,version,profile,paths,policy,created_at) VALUES (?,?,1,'local','[]','{}','now')"
	if _, err := db.Exec(policy, b.ID, id); err == nil {
		t.Fatal("политика чужой задачи принята")
	}
	if _, err := db.Exec(policy, a.ID, id); err != nil {
		t.Fatal(err)
	}
	const attempt = "INSERT INTO stage_attempts(session_id,task_id,version,stage_id,state,started_at,request) VALUES (?,?,?,'test','running','now','{}')"
	if _, err := db.Exec(attempt, a.ID, id, 2); err == nil {
		t.Fatal("принят запуск для несуществующей версии")
	}
	if _, err := db.Exec(attempt, a.ID, id, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(context.Background(), a.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM stage_attempts").Scan(&n); err != nil || n != 0 {
		t.Fatalf("журнал после удаления диалога: %d, %v", n, err)
	}
}

func TestTaskAuthorsMigrateFromV14(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{})
	task, err := s.CreateTask(ctx, x.ID, "old", history.TaskPolicy{Profile: "mr"})
	if err != nil {
		t.Fatal(err)
	}
	turn := hstTurn(t, s, x.ID)
	hstFinish(t, s, x.ID, turn, history.TurnDone)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE task_authors; DROP TABLE run_authors; DROP TABLE task_versions; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version=14"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	authors, err := s.TaskAuthors(ctx, x.ID, task.ID)
	if err != nil || len(authors) != 1 || authors[0].Source != "turn 1" || authors[0].Family != "" {
		t.Fatal(authors, err)
	}
}
