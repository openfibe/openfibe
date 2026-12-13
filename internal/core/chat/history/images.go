package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

// Картинки диалога (chat-images): история ссылается на них по id — sha256 данных.

// PutImage сохраняет картинку диалога и возвращает её id; повтор — та же строка.
func (s *Store) PutImage(ctx context.Context, sessionID, mediaType string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	id := hex.EncodeToString(sum[:])
	_, err := s.db.ExecContext(ctx, `INSERT INTO images (session_id, id, media_type, data) VALUES (?,?,?,?)
		ON CONFLICT(session_id, id) DO NOTHING`, sessionID, id, mediaType, data)
	if err != nil {
		return "", fmt.Errorf("save image: %w", err)
	}
	return id, nil
}

// Image возвращает картинку диалога; нет такой — ErrNotFound.
func (s *Store) Image(ctx context.Context, sessionID, id string) (mediaType string, data []byte, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT media_type, data FROM images WHERE session_id = ? AND id = ?",
		sessionID, id).Scan(&mediaType, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, fmt.Errorf("read image %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return "", nil, fmt.Errorf("read image %s: %w", id, err)
	}
	return mediaType, data, nil
}
