package history

// Устойчивый журнал попыток расхода сеанса (complete-token-accounting,
// tasks 1.5): состояния попыток пишутся в базу до публикации прогресса под
// уникальным ключом (session_id, key); восстановление закрывает осиротевшие
// попытки причиной interruption; повторное открытие и импорт отчёта идемпотентны.
// Промпты и результаты инструментов в журнал не входят.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// AttemptRecord — состояние одной попытки расхода: уникальный ключ, владелец,
// роль, модель и полоса, наблюдения usage и пропуски.
type AttemptRecord struct {
	Key          string
	RunID        int64 // прогон роя; 0 — прямой ход диалога
	Owner        string
	Role         string
	Model        string
	Band         string
	State        string
	Observations json.RawMessage
	Gaps         json.RawMessage
}

const attemptColumns = `key, run_id, owner, role, model, band, state, observations, gaps`

// SaveAttempt атомарно записывает состояние попытки под её уникальным ключом:
// повторная доставка того же ключа заменяет состояние, не дублируя частей.
func (s *Store) SaveAttempt(ctx context.Context, sessionID string, r AttemptRecord) error {
	if r.Key == "" {
		return fmt.Errorf("save usage attempt: empty key")
	}
	return s.tx(ctx, "save usage attempt", func(tx *sql.Tx) error {
		if err := exists(ctx, tx, sessionExists, sessionID); err != nil {
			return err
		}
		return importRunAttempts(ctx, tx, sessionID, r.RunID, []AttemptRecord{r})
	})
}

// Attempts возвращает попытки диалога по порядку фиксации.
func (s *Store) Attempts(ctx context.Context, sessionID string) ([]AttemptRecord, error) {
	return collect(ctx, s.db, "read usage attempts", func(scan func(...any) error) (AttemptRecord, error) {
		var r AttemptRecord
		var obs, gaps string
		if err := scan(&r.Key, &r.RunID, &r.Owner, &r.Role, &r.Model, &r.Band, &r.State, &obs, &gaps); err != nil {
			return AttemptRecord{}, err
		}
		r.Observations, r.Gaps = json.RawMessage(obs), json.RawMessage(gaps)
		return r, nil
	}, "SELECT "+attemptColumns+" FROM usage_attempts WHERE session_id = ? ORDER BY rowid", sessionID)
}

func importRunAttempts(ctx context.Context, tx *sql.Tx, sessionID string, runID int64, recs []AttemptRecord) error {
	for _, r := range recs {
		if r.Key == "" {
			return fmt.Errorf("import usage attempt: empty key")
		}
		r.RunID = runID
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_attempts (session_id, `+attemptColumns+`)
				VALUES (?,?,?,?,?,?,?,?,?,?)
				ON CONFLICT(session_id, key) DO UPDATE SET
					run_id = excluded.run_id, owner = excluded.owner, role = excluded.role,
					model = excluded.model, band = excluded.band, state = excluded.state,
					observations = excluded.observations, gaps = excluded.gaps`,
			sessionID, r.Key, r.RunID, r.Owner, r.Role, r.Model, r.Band, r.State,
			string(r.Observations), string(r.Gaps)); err != nil {
			return err
		}
	}
	return nil
}

// recoverUsageAttempts закрывает осиротевшие попытки: отправка была, штатного
// завершения нет — состояние interrupted и пропуск причиной прерывания.
// Повторное открытие идемпотентно: закрытые попытки не меняются.
func recoverUsageAttempts(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE usage_attempts SET
 state = CASE state WHEN 'planned' THEN 'uncertain' ELSE 'interrupted' END,
 gaps = CASE WHEN json_array_length(NULLIF(gaps,''))>0 THEN gaps ELSE '["interruption"]' END
 WHERE state IN ('sent','planned')`)
	return err
}
