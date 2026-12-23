package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
)

// Follow — согласие пользователя и контрольная точка продолжения одного списка.
type Follow struct {
	Phase, Progress, FinalStage, ArchiveDir     string
	Archive                                     *ArchiveProof
	CLI                                         *CLITrust
	ProfileKey                                  string `json:",omitempty"`
	Change, State, Code, Reason, Profile        string
	Limit, Spent, Reserved, Closed, Total, Idle int
	RunID, Selected, Retry                      int64
	Item, Head, GitDir, Waiting, Notice         string
	Task                                        TaskRef
	Ignored                                     []string
	Recovery                                    *Recovery
	Results                                     []Recovery
	Charges                                     map[int64]int
	Reservations                                map[int64]int `json:",omitempty"`
}

type CLITrust struct{ Path, Interpreter, Version, Digest string }
type ArchiveProof struct {
	Session, Change, Base, Approved, Tree, Commit, Inputs, Journal, Binding string
	Task                                                                    TaskRef
}

type Recovery struct {
	Checkpoint                                                  string `json:",omitempty"`
	Turn                                                        int    `json:",omitempty"`
	Stages                                                      string
	RunID                                                       int64
	Item, Profile, Base, Head, Inputs, GateHash, Output, Commit string
	Delivered, Passed                                           bool
	Tests                                                       []string
	Calls                                                       int
}

func (f Follow) Enabled() bool { return f.State == "active" || f.State == "paused" }

// SetReservation меняет только резерв указанного прогона. До выдачи ID
// новой записи используется ключ 0, в базу он не попадает.
func (f *Follow) SetReservation(id int64, amount int) {
	f.Reservations = maps.Clone(f.Reservations)
	if f.Reservations == nil {
		f.Reservations = make(map[int64]int)
	}
	f.Reserved += amount - f.Reservations[id]
	if amount == 0 {
		delete(f.Reservations, id)
	} else {
		f.Reservations[id] = amount
	}
}

func (s *Store) Follow(ctx context.Context, id string) (Follow, error) {
	var f Follow
	var data string
	if err := s.db.QueryRowContext(ctx, "SELECT follow FROM sessions WHERE id=?", id).Scan(&data); err != nil {
		return f, fmt.Errorf("read carry state: %w", err)
	}
	if data != "" {
		if err := json.Unmarshal([]byte(data), &f); err != nil {
			return f, fmt.Errorf("decode carry state: %w", err)
		}
	}
	// Старый снимок содержал только резерв текущего прогона.
	if f.Reserved > 0 && len(f.Reservations) == 0 && f.RunID != 0 {
		f.Reservations = map[int64]int{f.RunID: f.Reserved}
	}
	return f, nil
}

func saveFollow(ctx context.Context, tx *sql.Tx, id string, f Follow) error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, "UPDATE sessions SET follow=? WHERE id=?", string(data), id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) SaveFollow(ctx context.Context, id string, f Follow) error {
	return s.tx(ctx, "save carry state", func(tx *sql.Tx) error { return saveFollow(ctx, tx, id, f) })
}

// Старые базы могут уже содержать часть столбцов при восстановлении таблиц.
func migrateFollow(ctx context.Context, tx *sql.Tx) error {
	for _, c := range []struct{ table, name, def string }{
		{"sessions", "follow", "TEXT NOT NULL DEFAULT ''"},
		{"runs", "applied", "INTEGER NOT NULL DEFAULT 0"},
		{"runs", "execution_error", "INTEGER NOT NULL DEFAULT 0"},
		{"runs", "result_branch", "TEXT NOT NULL DEFAULT ''"},
		{"runs", "result_sha", "TEXT NOT NULL DEFAULT ''"},
		{"runs", "git_dir", "TEXT NOT NULL DEFAULT ''"},
		{"runs", "recovery_gate", "TEXT NOT NULL DEFAULT ''"},
	} {
		var found int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info(?) WHERE name=?", c.table, c.name).Scan(&found); err != nil {
			return err
		}
		if found == 0 {
			if _, err := tx.ExecContext(ctx, "ALTER TABLE "+c.table+" ADD COLUMN "+c.name+" "+c.def); err != nil {
				return err
			}
		}
	}
	return nil
}
