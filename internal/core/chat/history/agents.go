package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Agent — субагент хода: поручение, ответ и расход.
type Agent struct {
	ID           int64
	SessionID    string
	Turn         int
	Role         string
	Title        string
	Prompt       string
	Model        string
	State        TurnState
	Result       string // ответ или причина сбоя
	ContextUsed  int
	Window       int
	InputTokens  int
	OutputTokens int
	StartedAt    time.Time
	EndedAt      time.Time
}

// AddAgent записывает начало работы субагента.
func (s *Store) AddAgent(ctx context.Context, a Agent) (Agent, error) {
	a.State, a.StartedAt, a.EndedAt = TurnRunning, s.stamp(), time.Time{}
	err := s.tx(ctx, "add chat agent", func(tx *sql.Tx) error {
		if err := exists(ctx, tx, turnExists, a.SessionID, a.Turn); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO agents (session_id, turn, role, title, prompt, model, state, result,
			context_used, window, input_tokens, output_tokens, transcript, started_at, ended_at)
			VALUES (?,?,?,?,?,?,?,'',0,?,0,0,'',?,'')`,
			a.SessionID, a.Turn, a.Role, a.Title, a.Prompt, a.Model, a.State, a.Window, formatTime(a.StartedAt))
		if err != nil {
			return err
		}
		a.ID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Agent{}, err
	}
	return a, nil
}

// FinishAgent записывает итог идущего субагента: состояние, ответ, расход и транскрипт.
func (s *Store) FinishAgent(ctx context.Context, a Agent, transcript json.RawMessage) (Agent, error) {
	a.EndedAt = s.stamp()
	res, err := s.db.ExecContext(ctx, `UPDATE agents SET state = ?, result = ?, context_used = ?, window = ?,
		input_tokens = ?, output_tokens = ?, transcript = ?, ended_at = ? WHERE id = ? AND session_id = ? AND state = 'running'`,
		a.State, a.Result, a.ContextUsed, a.Window, a.InputTokens, a.OutputTokens, string(transcript), formatTime(a.EndedAt), a.ID, a.SessionID)
	if err := affected(res, err, ErrNotFound); err != nil {
		return Agent{}, fmt.Errorf("finish chat agent %d: %w", a.ID, err)
	}
	return a, nil
}

// Agents возвращает субагентов диалога по порядку.
func (s *Store) Agents(ctx context.Context, sessionID string) ([]Agent, error) {
	return collect(ctx, s.db, "read chat agents", func(scan func(...any) error) (Agent, error) {
		var a Agent
		var started, ended string
		err := scan(&a.ID, &a.SessionID, &a.Turn, &a.Role, &a.Title, &a.Prompt, &a.Model, &a.State, &a.Result,
			&a.ContextUsed, &a.Window, &a.InputTokens, &a.OutputTokens, &started, &ended)
		if err != nil {
			return Agent{}, err
		}
		if a.StartedAt, err = parseTime(started); err != nil {
			return Agent{}, err
		}
		a.EndedAt, err = parseTime(ended)
		return a, err
	}, `SELECT id, session_id, turn, role, title, prompt, model, state, result, context_used, window,
		input_tokens, output_tokens, started_at, ended_at FROM agents WHERE session_id = ? ORDER BY id`, sessionID)
}

// AgentTranscript возвращает транскрипт субагента; пока он работает — пусто.
func (s *Store) AgentTranscript(ctx context.Context, sessionID string, id int64) (json.RawMessage, error) {
	var text string
	err := s.db.QueryRowContext(ctx, "SELECT transcript FROM agents WHERE id = ? AND session_id = ?", id, sessionID).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read transcript of chat agent %d: %w", id, err)
	}
	return json.RawMessage(text), nil
}
