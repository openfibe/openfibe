package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// RunState — состояние прогона роя из диалога (add-gui, design §8.1).
type RunState string

const (
	RunProposed    RunState = "proposed"    // ждёт подтверждения
	RunRejected    RunState = "rejected"    // отклонён, прогона нет
	RunQueued      RunState = "queued"      // подтверждён, ждёт очереди
	RunTrying      RunState = "trying"      // идёт проба предложенного набора
	RunRunning     RunState = "running"     // идёт
	RunFinished    RunState = "finished"    // есть отчёт; Status — его статус
	RunFailed      RunState = "failed"      // отказ до отчёта; Error — причина
	RunInterrupted RunState = "interrupted" // остановлен или оборван вместе с приложением
)

// Spend — счёт одной полосы прогона: вызовы, токены входа (вместе с кэшем) и выхода.
// Разбивка входа (complete-token-accounting, шаблон миграции «сначала
// необязательные поля»): 0 означает, что поле не передавалось; старые записи
// читаются без них и не переписываются.
type Spend struct {
	Calls                    int `json:"calls"`
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
	OrdinaryInputTokens      int `json:"ordinary_input_tokens,omitempty"`
}

// RunUsage — счёт вызовов и токенов прогона по платной и бесплатной полосе
// (gui-agents-panel-history, design §3); форма та же, что у run.Usage.
type RunUsage struct {
	Version uint64 `json:"version,omitempty"`
	Paid    Spend  `json:"paid"`
	Free    Spend  `json:"free"`
}

// Run — прогон роя, предложенный в диалоге.
type Run struct {
	Applied, ExecutionError         bool
	ResultBranch, ResultSHA, GitDir string
	RecoveryGate                    string `json:"-"`

	ID           int64
	SessionID    string
	Card         int64 // номер карточки подтверждения, если она была
	ReserveModel string
	FromModel    bool // прогон инициирован оркестратором
	Task         string
	Reason       string
	Slider       string
	Base         string   // коммит, с которого пойдёт рой
	Dirty        []string // незакоммиченные файлы на момент предложения
	// Toolchain — предложенный набор (JSON); пусто — набор не предлагался.
	Toolchain json.RawMessage
	// Trial — итог неудачной пробы (JSON); пусто — пробы не было или она зелёная.
	Trial     json.RawMessage
	State     RunState
	TaskID    string // идентификатор прогона fibe (.fibe/runs/<TaskID>)
	Status    string // статус отчёта
	RunDir    string
	Error     string
	PaidCalls int
	// Usage — счёт вызовов и токенов прогона; nil — счёта нет (прогон вела
	// версия приложения без счёта).
	Usage     *RunUsage
	Noted     bool // итог передан оркестратору
	CreatedAt time.Time
	QueuedAt  time.Time // подтверждение: порядок очереди
	StartedAt time.Time
	EndedAt   time.Time
}

func validRunState(s RunState) bool {
	switch s {
	case RunProposed, RunRejected, RunQueued, RunTrying, RunRunning, RunFinished, RunFailed, RunInterrupted:
		return true
	}
	return false
}

// AddRun записывает предложение, ожидающее подтверждения.
func (s *Store) AddRun(ctx context.Context, r Run) (Run, error) {
	return s.insertRun(ctx, r, RunProposed, nil)
}

// AddQueuedRun записывает прогон сразу в очередь.
func (s *Store) AddQueuedRun(ctx context.Context, r Run) (Run, error) {
	return s.insertRun(ctx, r, RunQueued, nil)
}

func (s *Store) AddFollowRun(ctx context.Context, r Run, queued bool, f *Follow) (Run, error) {
	state := RunProposed
	if queued {
		state = RunQueued
	}
	return s.insertRun(ctx, r, state, f)
}
func (s *Store) insertRun(ctx context.Context, r Run, state RunState, f *Follow) (Run, error) {
	r.State, r.QueuedAt = state, time.Time{}
	r.CreatedAt = s.stamp()
	if state == RunQueued {
		r.QueuedAt = r.CreatedAt
	}
	err := s.tx(ctx, "add swarm run", func(tx *sql.Tx) error {
		if err := exists(ctx, tx, sessionExists, r.SessionID); err != nil {
			return err
		}
		dirty, err := json.Marshal(nonNil(r.Dirty))
		if err != nil {
			return err
		}
		usage, err := jsonRunUsage(r.Usage)
		if err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO runs (session_id, card, from_model, task, reason, slider, base, dirty, state,
			task_id, status, run_dir, error, paid_calls, noted, created_at, queued_at, started_at, ended_at, toolchain, trial, usage,reserve_model)
			VALUES (?,?,?,?,?,?,?,?,?,'','','','',0,0,?,?,'','',?,?,?,?)`,
			r.SessionID, r.Card, r.FromModel, r.Task, r.Reason, r.Slider, r.Base, string(dirty), r.State, formatTime(r.CreatedAt), formatOptionalTime(r.QueuedAt),
			string(r.Toolchain), string(r.Trial), usage, r.ReserveModel)
		if err != nil {
			return err
		}
		r.ID, err = res.LastInsertId()
		if err == nil {
			err = bindSpecRun(ctx, tx, r)
		}
		if err == nil && f != nil {
			amount := f.Reservations[0]
			f.SetReservation(0, 0)
			f.SetReservation(r.ID, amount)
			f.RunID = r.ID
			err = saveFollow(ctx, tx, r.SessionID, *f)
		}
		return err
	})
	if err != nil {
		return Run{}, err
	}
	return r, nil
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

const runColumns = `id, session_id, card, from_model, task, reason, slider, base, dirty, state, task_id, status, run_dir,
	error, paid_calls, noted, created_at, queued_at, started_at, ended_at, toolchain, trial, usage,reserve_model,applied,execution_error,result_branch,result_sha,git_dir,recovery_gate`

// jsonRunUsage — строка столбца usage: пустая — счёта нет.
func jsonRunUsage(u *RunUsage) (string, error) {
	if u == nil {
		return "", nil
	}
	raw, err := json.Marshal(u)
	if err != nil {
		return "", fmt.Errorf("run usage: %w", err)
	}
	return string(raw), nil
}

func scanRun(scan func(...any) error) (Run, error) {
	var r Run
	var dirty, created, queued, started, ended, toolchain, trial, usage string
	err := scan(&r.ID, &r.SessionID, &r.Card, &r.FromModel, &r.Task, &r.Reason, &r.Slider, &r.Base, &dirty, &r.State,
		&r.TaskID, &r.Status, &r.RunDir, &r.Error, &r.PaidCalls, &r.Noted, &created, &queued, &started, &ended, &toolchain, &trial, &usage, &r.ReserveModel, &r.Applied, &r.ExecutionError, &r.ResultBranch, &r.ResultSHA, &r.GitDir, &r.RecoveryGate)
	if err != nil {
		return Run{}, err
	}
	if err := json.Unmarshal([]byte(dirty), &r.Dirty); err != nil {
		return Run{}, fmt.Errorf("run %d: dirty files: %w", r.ID, err)
	}
	if toolchain != "" {
		r.Toolchain = json.RawMessage(toolchain)
	}
	if trial != "" {
		r.Trial = json.RawMessage(trial)
	}
	if usage != "" {
		var u RunUsage
		if err := json.Unmarshal([]byte(usage), &u); err != nil {
			return Run{}, fmt.Errorf("run %d: usage: %w", r.ID, err)
		}
		r.Usage = &u
	}
	if r.CreatedAt, err = parseTime(created); err != nil {
		return Run{}, err
	}
	if r.QueuedAt, err = parseOptionalTime(queued); err != nil {
		return Run{}, err
	}
	if r.StartedAt, err = parseOptionalTime(started); err != nil {
		return Run{}, err
	}
	r.EndedAt, err = parseOptionalTime(ended)
	return r, err
}

func parseOptionalTime(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	return parseTime(v)
}

func formatOptionalTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return formatTime(t)
}

// Runs возвращает прогоны диалога по порядку.
func (s *Store) Runs(ctx context.Context, sessionID string) ([]Run, error) {
	return collect(ctx, s.db, "read swarm runs", scanRun,
		"SELECT "+runColumns+" FROM runs WHERE session_id = ? ORDER BY id", sessionID)
}

// AllRuns возвращает прогоны всех диалогов по порядку id.
func (s *Store) AllRuns(ctx context.Context) ([]Run, error) {
	return collect(ctx, s.db, "read all swarm runs", scanRun,
		"SELECT "+runColumns+" FROM runs ORDER BY id ASC")
}

// GetRun возвращает прогон диалога; чужой или несуществующий — ErrNotFound.
func (s *Store) GetRun(ctx context.Context, sessionID string, id int64) (Run, error) {
	r, err := scanRun(s.db.QueryRowContext(ctx, "SELECT "+runColumns+" FROM runs WHERE session_id = ? AND id = ?", sessionID, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, fmt.Errorf("read swarm run %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return Run{}, fmt.Errorf("read swarm run %d: %w", id, err)
	}
	return r, nil
}

func (s *Store) RunByID(ctx context.Context, id int64) (Run, error) {
	r, err := scanRun(s.db.QueryRowContext(ctx, "SELECT "+runColumns+" FROM runs WHERE id = ?", id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, fmt.Errorf("read swarm run %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return Run{}, fmt.Errorf("read swarm run %d: %w", id, err)
	}
	return r, nil
}

// QueuedRuns — подтверждённые прогоны всех диалогов в порядке подтверждения
// (очередь приложения одна: стенд держит один рой).
func (s *Store) QueuedRuns(ctx context.Context) ([]Run, error) {
	return collect(ctx, s.db, "read queued swarm runs", scanRun,
		"SELECT "+runColumns+" FROM runs WHERE state = 'queued' ORDER BY queued_at, id")
}

// UpdateRun записывает изменяемые поля прогона: всё, кроме диалога, источника, причины и
// времени создания; карточку — только первую (прогон пишется раньше неё).
func (s *Store) UpdateRun(ctx context.Context, r Run) error { return s.UpdateRunUsage(ctx, r, nil) }

// UpdateRunUsage сохраняет снимок прогона вместе с попытками одной транзакцией.
func (s *Store) UpdateRunUsage(ctx context.Context, r Run, records []AttemptRecord) error {
	return s.SaveRunFollow(ctx, r, records, nil)
}
func (s *Store) SaveRunFollow(ctx context.Context, r Run, records []AttemptRecord, f *Follow) error {
	if !validRunState(r.State) {
		return fmt.Errorf("update swarm run %d: unknown state %q", r.ID, r.State)
	}
	dirty, err := json.Marshal(nonNil(r.Dirty))
	if err != nil {
		return err
	}
	usage, err := jsonRunUsage(r.Usage)
	if err != nil {
		return err
	}
	return s.tx(ctx, "update swarm run", func(tx *sql.Tx) error {
		if err := importRunAttempts(ctx, tx, r.SessionID, r.ID, records); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `UPDATE runs SET card = CASE WHEN card = 0 THEN ? ELSE card END, task = ?, slider = ?, base = ?, dirty = ?, state = ?,
			task_id = ?, status = ?, run_dir = ?, error = ?, paid_calls = ?, noted = ?, queued_at = ?, started_at = ?, ended_at = ?,
			toolchain = ?, trial = ?, usage = ?,reserve_model=?,applied=max(applied,?),execution_error=?,result_branch=?,result_sha=?,git_dir=?,recovery_gate=?
			WHERE id = ? AND session_id = ?`,
			r.Card, r.Task, r.Slider, r.Base, string(dirty), r.State, r.TaskID, r.Status, r.RunDir, r.Error, r.PaidCalls, r.Noted,
			formatOptionalTime(r.QueuedAt), formatOptionalTime(r.StartedAt), formatOptionalTime(r.EndedAt),
			string(r.Toolchain), string(r.Trial), usage, r.ReserveModel, r.Applied, r.ExecutionError, r.ResultBranch, r.ResultSHA, r.GitDir, r.RecoveryGate, r.ID, r.SessionID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, fmt.Errorf("swarm run %d: %w", r.ID, ErrNotFound))
		}
		if f != nil {
			if err := saveFollow(ctx, tx, r.SessionID, *f); err != nil {
				return err
			}
		}
		return touch(ctx, tx, r.SessionID, s.stamp())
	})
}

// recoverRuns: подтверждённый, но не начатый прогон (и прогон в пробе набора) снова ждёт подтверждения,
// идущий становится прерванным — после запуска приложения ни один не идёт сам.
func recoverRuns(ctx context.Context, tx *sql.Tx, at string) error {
	if _, err := tx.ExecContext(ctx, "UPDATE runs SET state = 'proposed', queued_at = '' WHERE state IN ('queued', 'trying')"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE runs SET state = 'interrupted', ended_at = ? WHERE state = 'running'", at)
	return err
}
