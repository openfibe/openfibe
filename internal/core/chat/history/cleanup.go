package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

type Transfer struct {
	GitDir, Destination, Branch, Before, Tree, Head string
	Paths                                           []string
}

type CleanupBranch struct{ Name, SHA, Reason string }
type Cleanup struct {
	ID, Token, Source, Path, Branch, Head, Target, TargetSHA, Method, Archive, Manifest, Runs, GitDir, Destination string
	Version                                                                                                        int64
	Delete, Keep, Deleted                                                                                          []CleanupBranch
	Removed, Complete                                                                                              bool
	Error                                                                                                          string
}

func (s *Store) Transfers(ctx context.Context, id string) ([]Transfer, error) {
	return collect(ctx, s.db, "read transfers", func(scan func(...any) error) (Transfer, error) {
		var x Transfer
		var data []byte
		if err := scan(&data); err != nil {
			return x, err
		}
		err := json.Unmarshal(data, &x)
		return x, err
	}, "SELECT data FROM transfers WHERE session_id=? ORDER BY rowid", id)
}

func (s *Store) Cleanup(ctx context.Context, id string) (Cleanup, error) {
	var x Cleanup
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT data FROM cleanup WHERE session_id=?", id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return x, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &x)
	}
	if err != nil {
		return x, fmt.Errorf("read cleanup journal: %w", err)
	}
	return x, nil
}

// Публикация архива, новые пути карточек и контрольная точка неделимы.
func (s *Store) SaveCleanup(ctx context.Context, x Cleanup, paths map[int64]string) error {
	return s.tx(ctx, "save cleanup journal", func(tx *sql.Tx) error {
		for run, path := range paths {
			res, err := tx.ExecContext(ctx, "UPDATE runs SET run_dir=? WHERE session_id=? AND id=?", path, x.ID, run)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return errors.Join(err, ErrNotFound)
			}
		}
		data, err := json.Marshal(x)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO cleanup(session_id,data) VALUES(?,?) ON CONFLICT(session_id) DO UPDATE SET data=excluded.data", x.ID, data)
		return err
	})
}
