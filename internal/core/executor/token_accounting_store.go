package executor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// AttemptJournal хранит одну запись на попытку. Ключи событий и состояние
// фиксируются одной операцией SQLite, включая завершение отменённого запроса.
type AttemptJournal struct{ path string }

func NewAttemptJournal(path string) *AttemptJournal { return &AttemptJournal{path: path} }

func (j *AttemptJournal) open() (*sql.DB, error) {
	path, err := filepath.Abs(j.path)
	if err != nil {
		return nil, fmt.Errorf("resolve attempt journal: %w", err)
	}
	uri := url.URL{Scheme: "file", Path: path}
	return sql.Open("sqlite", uri.String())
}

func (j *AttemptJournal) Save(r Record) error {
	if err := os.MkdirAll(filepath.Dir(j.path), 0700); err != nil {
		return fmt.Errorf("create attempt journal directory: %w", err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("encode attempt: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := j.open()
	if err != nil {
		return fmt.Errorf("open attempt journal: %w", err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS attempts(id TEXT PRIMARY KEY, data BLOB NOT NULL)"); err != nil {
		return fmt.Errorf("create attempt table: %w", err)
	}
	_, err = db.ExecContext(ctx, "INSERT INTO attempts VALUES(?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data", r.Attempt.ID, raw)
	if err != nil {
		return fmt.Errorf("save attempt: %w", err)
	}
	return nil
}

func (j *AttemptJournal) Load() ([]Record, error) {
	if _, err := os.Stat(j.path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("inspect attempt journal: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := j.open()
	if err != nil {
		return nil, fmt.Errorf("open attempt journal: %w", err)
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT data FROM attempts ORDER BY rowid")
	if err != nil {
		return nil, fmt.Errorf("read attempt journal: %w", err)
	}
	defer rows.Close()
	var records []Record
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("read attempt: %w", err)
		}
		var r Record
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, fmt.Errorf("decode attempt: %w", err)
		}
		records = append(records, r)
	}
	return records, rows.Err()
}
