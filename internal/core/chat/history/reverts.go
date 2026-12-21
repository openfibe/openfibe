package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Action — действие диалога, изменившее рабочую копию: снимки до и после
// (design §7.2). Message — последнее сообщение диалога в момент действия.
type Action struct {
	ID        int64
	SessionID string
	Turn      int // 0 — вне хода (откат и его отмена)
	Message   int64
	Tool      string
	ToolID    string // id вызова инструмента в ответе модели; "" — не вызов (откат, применение роя)
	Before    string
	After     string // "" — снимок после не снят
	Head      string // HEAD пользователя перед действием; "" — не репозиторий
	CreatedAt time.Time
}

// AddAction записывает действие.
func (s *Store) AddAction(ctx context.Context, a Action) (Action, error) {
	return s.addAction(ctx, a, 0)
}

// AddLocalAction одной транзакцией сохраняет откат и подтверждает применение.
func (s *Store) AddLocalAction(ctx context.Context, a Action, turn int) (Action, error) {
	if turn <= 0 {
		return Action{}, errors.New("apply local patch: invalid turn")
	}
	return s.addAction(ctx, a, turn)
}

func (s *Store) addAction(ctx context.Context, a Action, localTurn int) (Action, error) {
	if a.Tool == "" {
		return Action{}, errors.New("add chat action: tool is not set")
	}
	a.CreatedAt = s.stamp()
	err := s.tx(ctx, "add chat action", func(tx *sql.Tx) error {
		if err := exists(ctx, tx, sessionExists, a.SessionID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO actions (session_id, turn, message, tool, tool_id, before, after, head, created_at)
			VALUES (?,?,?,?,?,?,?,?,?)`, a.SessionID, a.Turn, a.Message, a.Tool, a.ToolID, a.Before, a.After, a.Head, formatTime(a.CreatedAt))
		if err != nil {
			return err
		}
		a.ID, err = res.LastInsertId()
		if err != nil || localTurn == 0 {
			return err
		}
		updated, err := tx.ExecContext(ctx, "UPDATE local_attempts SET data=json_set(data,'$.State','applied') WHERE session_id=? AND turn=? AND json_extract(data,'$.State')='applying'", a.SessionID, localTurn)
		return affected(updated, err, ErrNotFound)
	})
	if err != nil {
		return Action{}, err
	}
	return a, nil
}

// Actions — действия диалога с Message >= from, по порядку.
func (s *Store) Actions(ctx context.Context, sessionID string, from int64) ([]Action, error) {
	return collect(ctx, s.db, "read chat actions", func(scan func(...any) error) (Action, error) {
		var a Action
		var created string
		if err := scan(&a.ID, &a.SessionID, &a.Turn, &a.Message, &a.Tool, &a.ToolID, &a.Before, &a.After, &a.Head, &created); err != nil {
			return Action{}, err
		}
		var err error
		a.CreatedAt, err = parseTime(created)
		return a, err
	}, `SELECT id, session_id, turn, message, tool, tool_id, before, after, head, created_at
		FROM actions WHERE session_id = ? AND message >= ? ORDER BY id`, sessionID, from)
}

// RevertKind — что возвращает откат.
type RevertKind string

const (
	RevertAll    RevertKind = "all"    // файлы и диалог
	RevertFiles  RevertKind = "files"  // только файлы
	RevertDialog RevertKind = "dialog" // только диалог
)

// RevertState — состояние отката.
type RevertState string

const (
	RevertApplying RevertState = "applying" // файлы пишутся или запись оборвалась
	RevertDone     RevertState = "done"     // можно отменить
	RevertUndone   RevertState = "undone"   // отменён
	RevertSealed   RevertState = "sealed"   // после него было сообщение: не отменяется
)

// RevertPath — цель записи пути; Mode "" — путь удаляется.
type RevertPath struct {
	Path string `json:"path"`
	Mode string `json:"mode,omitempty"`
	Blob string `json:"blob,omitempty"`
}

// Revert — откат к сообщению: снимки до и после, цели путей, состояние.
type Revert struct {
	ID        int64
	SessionID string
	Message   int64
	Kind      RevertKind
	Before    string
	After     string
	Paths     []RevertPath
	State     RevertState
	CreatedAt time.Time
}

// AddRevert записывает начатый откат. Откат с диалогом в той же транзакции убирает
// сообщения начиная с Message и сжатия, их содержащие, ещё не убранные другим откатом.
func (s *Store) AddRevert(ctx context.Context, r Revert) (Revert, error) {
	switch r.Kind {
	case RevertAll, RevertFiles, RevertDialog:
	default:
		return Revert{}, fmt.Errorf("add chat revert: unexpected kind %q", r.Kind)
	}
	paths, err := json.Marshal(r.Paths)
	if err != nil {
		return Revert{}, fmt.Errorf("add chat revert: %w", err)
	}
	r.State, r.CreatedAt = RevertApplying, s.stamp()
	err = s.tx(ctx, "add chat revert", func(tx *sql.Tx) error {
		if err := exists(ctx, tx, "SELECT 1 FROM messages WHERE session_id = ? AND id = ?", r.SessionID, r.Message); err != nil {
			return err
		}
		// Откат — изменение диалога: срок хранения снимков считается и от него.
		if err := touch(ctx, tx, r.SessionID, r.CreatedAt); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO reverts (session_id, message, kind, before, after, paths, state, created_at)
			VALUES (?,?,?,?,?,?,?,?)`, r.SessionID, r.Message, r.Kind, r.Before, r.After, string(paths), r.State, formatTime(r.CreatedAt))
		if err != nil {
			return err
		}
		if r.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		if r.Kind == RevertFiles {
			return nil
		}
		if _, err = tx.ExecContext(ctx, "UPDATE messages SET reverted_by = ? WHERE session_id = ? AND id >= ? AND reverted_by = 0",
			r.ID, r.SessionID, r.Message); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE compactions SET reverted_by = ? WHERE session_id = ? AND up_to >= ? AND reverted_by = 0",
			r.ID, r.SessionID, r.Message)
		return err
	})
	if err != nil {
		return Revert{}, err
	}
	return r, nil
}

// FinishRevert переводит применяемый откат в done; after — снимок после него.
func (s *Store) FinishRevert(ctx context.Context, id int64, after string) error {
	res, err := s.db.ExecContext(ctx, "UPDATE reverts SET state = ?, after = ? WHERE id = ? AND state = ?",
		RevertDone, after, id, RevertApplying)
	if err := affected(res, err, ErrNotFound); err != nil {
		return fmt.Errorf("finish chat revert %d: %w", id, err)
	}
	return nil
}

// UndoRevert отменяет применяемый или законченный откат и возвращает убранные им сообщения.
func (s *Store) UndoRevert(ctx context.Context, id int64) error {
	return s.tx(ctx, "undo chat revert", func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, "UPDATE reverts SET state = ? WHERE id = ? AND state IN (?, ?)",
			RevertUndone, id, RevertApplying, RevertDone)
		if err := affected(res, err, ErrNotFound); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET updated_at = ? WHERE id = (SELECT session_id FROM reverts WHERE id = ?)",
			formatTime(s.stamp()), id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE messages SET reverted_by = 0 WHERE reverted_by = ?", id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE compactions SET reverted_by = 0 WHERE reverted_by = ?", id)
		return err
	})
}

// SealReverts запечатывает законченные откаты диалога: после сообщения их не отменить.
func (s *Store) SealReverts(ctx context.Context, sessionID string) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE reverts SET state = ? WHERE session_id = ? AND state = ?",
		RevertSealed, sessionID, RevertDone); err != nil {
		return fmt.Errorf("seal chat reverts: %w", err)
	}
	return nil
}

const selectReverts = `SELECT id, session_id, message, kind, before, after, paths, state, created_at FROM reverts WHERE session_id = ? `

func scanRevert(scan func(...any) error) (Revert, error) {
	var r Revert
	var paths, created string
	err := scan(&r.ID, &r.SessionID, &r.Message, &r.Kind, &r.Before, &r.After, &paths, &r.State, &created)
	if err == nil {
		err = json.Unmarshal([]byte(paths), &r.Paths)
	}
	if err == nil {
		r.CreatedAt, err = parseTime(created)
	}
	return r, err
}

// LastRevert — последний откат диалога; false — откатов не было.
func (s *Store) LastRevert(ctx context.Context, sessionID string) (Revert, bool, error) {
	r, err := scanRevert(s.db.QueryRowContext(ctx, selectReverts+"ORDER BY id DESC LIMIT 1", sessionID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Revert{}, false, nil
	}
	if err != nil {
		return Revert{}, false, fmt.Errorf("read chat revert: %w", err)
	}
	return r, true, nil
}

// DoneReverts — законченные и ещё не запечатанные откаты диалога по порядку.
func (s *Store) DoneReverts(ctx context.Context, sessionID string) ([]Revert, error) {
	return collect(ctx, s.db, "read chat reverts", scanRevert, selectReverts+"AND state = ? ORDER BY id", sessionID, RevertDone)
}
