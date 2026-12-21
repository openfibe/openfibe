package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ClaudeLink — сессия claude, которая ведёт диалог (add-gui 6.3). Synced — последнее
// сообщение диалога, которое эта сессия знает; Model и Prompt — профиль и отпечаток
// системного промпта, с которыми она начата: другие значат новую сессию. Reverts —
// последний откат, убравший сообщения до её начала: пересказ их уже не содержал.
type ClaudeLink struct {
	SessionID string
	ClaudeID  string
	Model     string
	Prompt    string
	Synced    int64
	Reverts   int64
}

// ClaudeLink возвращает связь диалога id; false — её нет.
func (s *Store) ClaudeLink(ctx context.Context, id string) (ClaudeLink, bool, error) {
	l := ClaudeLink{SessionID: id}
	err := s.db.QueryRowContext(ctx, "SELECT claude_id, model, prompt, synced, reverts FROM claude_links WHERE session_id = ?", id).
		Scan(&l.ClaudeID, &l.Model, &l.Prompt, &l.Synced, &l.Reverts)
	if errors.Is(err, sql.ErrNoRows) {
		return ClaudeLink{}, false, nil
	}
	if err != nil {
		return ClaudeLink{}, false, fmt.Errorf("read claude session of chat %s: %w", id, err)
	}
	return l, true, nil
}

// SetClaudeLink записывает связь диалога, заменяя прежнюю.
func (s *Store) SetClaudeLink(ctx context.Context, l ClaudeLink) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO claude_links (session_id, claude_id, model, prompt, synced, reverts, updated_at) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET claude_id = excluded.claude_id, model = excluded.model, prompt = excluded.prompt,
		synced = excluded.synced, reverts = excluded.reverts, updated_at = excluded.updated_at`,
		l.SessionID, l.ClaudeID, l.Model, l.Prompt, l.Synced, l.Reverts, formatTime(s.stamp()))
	if err != nil {
		return fmt.Errorf("write claude session of chat %s: %w", l.SessionID, err)
	}
	return nil
}

// DropClaudeLink забывает сессию claude диалога: следующий ход начнёт новую.
func (s *Store) DropClaudeLink(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM claude_links WHERE session_id = ?", id); err != nil {
		return fmt.Errorf("forget claude session of chat %s: %w", id, err)
	}
	return nil
}

// SessionForThread возвращает только однозначную связь. Никакого выбора
// по времени создания, открытой вкладке или каталогу проекта.
func (s *Store) SessionForThread(ctx context.Context, thread string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT min(session_id) FROM claude_links
 WHERE claude_id=? AND claude_id<>'' HAVING count(*)=1`, thread).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("resolve Codex thread: %w", err)
	}
	return id, nil
}
