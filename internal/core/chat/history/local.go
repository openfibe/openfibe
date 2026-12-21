package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// LocalAttempt — отдельное задание без статуса победителя роя.
type LocalAttempt struct {
	ChatFallback                                                   bool
	IndexPending                                                   bool
	CreatedAt                                                      time.Time
	ExchangeDir                                                    string
	SelectionID                                                    int
	MessageID                                                      int64
	Permissions                                                    map[string]uint32
	SelectionResponses, SelectionInput, SelectionOutput, PaidCalls int
	BeforeTree                                                     string
	ApplyMessage                                                   int64
	BeforeFiles, AfterFiles                                        map[string]string

	Turn                                                    int
	Route, Profile, Model, State, Task, Reason, Error, Base string
	Files                                                   []string
	Checks                                                  []LocalCheck
	Patch, Checksum                                         string
	SelectionMS, WorkMS, CheckMS                            int64
	Responses, Input, Output                                int
	Incomplete                                              bool
}

type LocalCheck struct {
	Dir, Command, Outcome, Output string
	DurationMS                    int64
}

func (s *Store) SaveLocal(ctx context.Context, id string, a LocalAttempt) error {
	b, err := json.Marshal(a)
	if err != nil {
		return fmt.Errorf("encode local attempt: %w", err)
	}
	return s.tx(ctx, "save local attempt", func(tx *sql.Tx) error {
		if a.Turn > 0 && a.SelectionID < 0 {
			if _, err := tx.ExecContext(ctx, "DELETE FROM local_attempts WHERE session_id=? AND turn=?", id, a.SelectionID); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO local_attempts(session_id,turn,data) VALUES(?,?,?)
 ON CONFLICT(session_id,turn) DO UPDATE SET data=excluded.data`, id, a.Turn, string(b))
		if err != nil {
			return fmt.Errorf("save local attempt: %w", err)
		}
		return nil
	})
}

// NewSelection выделяет ключ до появления хода. Номера ходов всегда положительны.
func (s *Store) NewSelection(ctx context.Context, id string, a LocalAttempt) (LocalAttempt, error) {
	err := s.tx(ctx, "start local selection", func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT min(coalesce(min(json_extract(data,'$.SelectionID')),0),0)-1 FROM local_attempts WHERE session_id=?", id).Scan(&a.Turn); err != nil {
			return err
		}
		a.SelectionID = a.Turn
		a.CreatedAt = s.stamp()
		b, err := json.Marshal(a)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO local_attempts(session_id,turn,data) VALUES(?,?,?)", id, a.Turn, string(b))
		return err
	})
	return a, err
}

func (s *Store) LocalAttempts(ctx context.Context, id string) ([]LocalAttempt, error) {
	return collect(ctx, s.db, "load local attempts", func(scan func(...any) error) (LocalAttempt, error) {
		var a LocalAttempt
		var data string
		if err := scan(&data); err != nil {
			return a, err
		}
		err := json.Unmarshal([]byte(data), &a)
		return a, err
	}, `SELECT data FROM local_attempts WHERE session_id=? ORDER BY turn`, id)
}

type PendingLocal struct {
	SessionID string
	Attempt   LocalAttempt
}

func (s *Store) PendingLocals(ctx context.Context) ([]PendingLocal, error) {
	return collect(ctx, s.db, "read pending local applications", func(scan func(...any) error) (PendingLocal, error) {
		var row PendingLocal
		var data string
		if err := scan(&row.SessionID, &data); err != nil {
			return row, err
		}
		err := json.Unmarshal([]byte(data), &row.Attempt)
		return row, err
	}, "SELECT session_id,data FROM local_attempts WHERE json_extract(data,'$.State')='applying' OR json_extract(data,'$.IndexPending')=1")
}
