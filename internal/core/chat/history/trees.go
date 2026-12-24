package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Tree живёт дольше переписки. Version защищает от запоздалой записи.
type Tree struct {
	PendingTransfer                                                      *Transfer
	SourceGitDir, BaseBranch                                             string
	ID, Project, Source, Path, Root, Common, GitDir, Branch, Base, State string
	Baseline, Pending                                                    string
	Version, OldMessage, OldRun                                          int64
	PrepareError                                                         string
}

func (s *Store) ReserveTree(ctx context.Context, t Tree) (Tree, error) {
	t.State = "preparing"
	t.Version = 1
	err := s.tx(ctx, "reserve chat worktree", func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT repo,coalesce((SELECT max(id) FROM messages WHERE session_id=?1),0),coalesce((SELECT max(id) FROM runs WHERE session_id=?1),0) FROM sessions WHERE id=?1`, t.ID).Scan(&t.Project, &t.OldMessage, &t.OldRun); err != nil {
			return err
		}
		data, err := json.Marshal(t)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO session_trees(session,path,project,version,data) VALUES(?,?,?,?,?)", t.ID, t.Path, t.Project, t.Version, data); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM claude_links WHERE session_id=?", t.ID)
		return err
	})
	return t, err
}

func (s *Store) SaveTree(ctx context.Context, t Tree) (Tree, error) {
	return s.SaveTransfer(ctx, t, nil)
}
func (s *Store) SaveTransfer(ctx context.Context, t Tree, transfer *Transfer) (Tree, error) {
	t.Version++
	data, err := json.Marshal(t)
	if err != nil {
		return t, fmt.Errorf("encode chat worktree: %w", err)
	}
	err = s.tx(ctx, "save chat worktree", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE session_trees SET version=?, data=? WHERE session=? AND version=? AND path=?", t.Version, data, t.ID, t.Version-1, t.Path)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("chat worktree changed, refresh and retry")
		}
		if transfer != nil {
			raw, err := json.Marshal(transfer)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO transfers(session_id,data) VALUES(?,?)", t.ID, raw)
			return err
		}
		return nil
	})
	return t, err
}

func (s *Store) ProjectForRoot(ctx context.Context, root string) (string, error) {
	var project string
	err := s.db.QueryRowContext(ctx, `SELECT project FROM session_trees WHERE json_extract(CAST(data AS TEXT),'$.Root')=?`, root).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return root, nil
	}
	if err != nil {
		return "", fmt.Errorf("resolve worktree project: %w", err)
	}
	return project, nil
}

func scanTree(scan func(...any) error) (Tree, error) {
	var b []byte
	var t Tree
	if err := scan(&b); err != nil {
		return t, err
	}
	if err := json.Unmarshal(b, &t); err != nil {
		return t, fmt.Errorf("decode chat worktree: %w", err)
	}
	return t, nil
}

func (s *Store) Tree(ctx context.Context, id string) (Tree, error) {
	t, err := scanTree(s.db.QueryRowContext(ctx, "SELECT data FROM session_trees WHERE session=?", id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Tree{}, nil
	}
	if err != nil {
		return t, fmt.Errorf("load chat worktree: %w", err)
	}
	return t, nil
}

func (s *Store) Trees(ctx context.Context, project string) ([]Tree, error) {
	return collect(ctx, s.db, "list chat worktrees", scanTree, "SELECT data FROM session_trees WHERE project=? ORDER BY path", project)
}
