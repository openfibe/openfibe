package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// UI возвращает состояние окна приложения по ключу (вкладки, недавние проекты,
// вид; design §3); nil — значения нет.
func (s *Store) UI(ctx context.Context, key string) (json.RawMessage, error) {
	var v string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM ui_state WHERE key = ?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read window state %q: %w", key, err)
	}
	return json.RawMessage(v), nil
}

// SetUI записывает состояние окна по ключу; неверный JSON не записывается.
func (s *Store) SetUI(ctx context.Context, key string, value json.RawMessage) error {
	if key == archiveCLIKey {
		return errors.New("use the trusted OpenSpec installation confirmation")
	}
	return s.setUI(ctx, key, value)
}

func (s *Store) setUI(ctx context.Context, key string, value json.RawMessage) error {
	if !json.Valid(value) {
		return fmt.Errorf("write window state %q: value is not valid JSON", key)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO ui_state (key, value, updated_at) VALUES (?,?,?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, string(value), formatTime(s.stamp()))
	if err != nil {
		return fmt.Errorf("write window state %q: %w", key, err)
	}
	return nil
}

const archiveCLIKey = "openfibe.archive.installation"

func (s *Store) SaveCLITrust(ctx context.Context, v CLITrust) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode trusted OpenSpec installation: %w", err)
	}
	return s.setUI(ctx, archiveCLIKey, data)
}

func (s *Store) TrustedCLI(ctx context.Context) (*CLITrust, error) {
	data, err := s.UI(ctx, archiveCLIKey)
	if err != nil || data == nil {
		return nil, err
	}
	var v CLITrust
	if err = json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("read trusted OpenSpec installation: %w", err)
	}
	return &v, nil
}
