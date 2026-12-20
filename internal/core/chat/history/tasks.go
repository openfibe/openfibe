package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// TaskPolicy — неизменяемая версия политики задачи. Пустой Profile — политика
// отключена. Policy — непрозрачный JSON вызывающего кода, Paths — пути проекта.
type TaskPolicy struct {
	Version   int
	Profile   string
	Paths     []string
	Policy    json.RawMessage
	CreatedAt time.Time
}

// Task — задача диалога. Policy — её последняя версия; закрытая задача хранит
// время закрытия и итоговый статус.
type Task struct {
	ID          int64
	SessionID   string
	Title       string
	Active      bool
	CreatedAt   time.Time
	ClosedAt    time.Time
	FinalStatus string
	Policy      TaskPolicy
}

// TaskRef — неизменяемая привязка хода к задаче и версии её политики.
type TaskRef struct {
	TaskID  int64
	Version int
}

// StageAttempt — попытка этапа задачи. Result заполняется только при завершении,
// пока попытка идёт, это {}.
type StageAttempt struct {
	ID        int64
	SessionID string
	TaskID    int64
	Version   int
	StageID   string
	State     string
	StartedAt time.Time
	EndedAt   time.Time
	Request   json.RawMessage
	Result    json.RawMessage
}

const taskExists = "SELECT 1 FROM chat_tasks WHERE session_id = ? AND id = ?"

// Отсутствующее поле имеет значение {}, переданное обязано быть валидным JSON.
func taskJSON(raw json.RawMessage) (json.RawMessage, error) {
	if raw == nil {
		return json.RawMessage("{}"), nil
	}
	if !json.Valid(raw) {
		return nil, errors.New("invalid JSON")
	}
	return slices.Clone(raw), nil
}

func insertPolicy(ctx context.Context, tx *sql.Tx, t Task, p TaskPolicy, at time.Time) (TaskPolicy, error) {
	var err error
	p.Policy, err = taskJSON(p.Policy)
	if err != nil {
		return TaskPolicy{}, fmt.Errorf("encode task policy: %w", err)
	}
	p.Paths = slices.Clone(nonNil(p.Paths))
	paths, err := json.Marshal(p.Paths)
	if err != nil {
		return TaskPolicy{}, fmt.Errorf("encode task paths: %w", err)
	}
	p.Version, p.CreatedAt = t.Policy.Version+1, at
	_, err = tx.ExecContext(ctx, `INSERT INTO task_policies
		(session_id, task_id, version, profile, paths, policy, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, t.SessionID, t.ID, p.Version, p.Profile, string(paths), string(p.Policy), formatTime(at))
	return p, err
}

// Один порядок полей для списка версий и текущей политики задачи.
func scanTaskPolicy(scan func(...any) error) (TaskPolicy, error) {
	var p TaskPolicy
	var paths, policy, created string
	if err := scan(&p.Version, &p.Profile, &paths, &policy, &created); err != nil {
		return TaskPolicy{}, err
	}
	if err := json.Unmarshal([]byte(paths), &p.Paths); err != nil {
		return TaskPolicy{}, fmt.Errorf("decode task paths: %w", err)
	}
	p.Policy = json.RawMessage(policy)
	var err error
	p.CreatedAt, err = parseTime(created)
	return p, err
}

// selectTaskWithPolicy — задача вместе с последней версией её политики.
const selectTaskWithPolicy = `SELECT t.id, t.session_id, t.title, t.active, t.created_at, t.closed_at, t.final_status,
	p.version, p.profile, p.paths, p.policy, p.created_at
	FROM chat_tasks t
	JOIN task_policies p ON p.session_id = t.session_id AND p.task_id = t.id
		AND p.version = (SELECT MAX(version) FROM task_policies
			WHERE session_id = t.session_id AND task_id = t.id)
	WHERE t.session_id = ? `

func scanTask(scan func(...any) error) (Task, error) {
	var t Task
	var created, closed string
	p, err := scanTaskPolicy(func(dest ...any) error {
		fields := []any{&t.ID, &t.SessionID, &t.Title, &t.Active, &created, &closed, &t.FinalStatus}
		return scan(append(fields, dest...)...)
	})
	if err != nil {
		return Task{}, err
	}
	t.Policy = p
	if t.CreatedAt, err = parseTime(created); err != nil {
		return Task{}, err
	}
	t.ClosedAt, err = parseTime(closed)
	return t, err
}

func openTask(ctx context.Context, tx *sql.Tx, sessionID string, taskID int64) (Task, error) {
	t, err := scanTask(tx.QueryRowContext(ctx, selectTaskWithPolicy+"AND t.id = ?", sessionID, taskID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	if !t.ClosedAt.IsZero() {
		return Task{}, errors.New("task is closed")
	}
	return t, nil
}

// Проверка занятости и изменение выполняются под одной блокировкой записи.
func (s *Store) mutateTasks(ctx context.Context, op, sessionID string, change func(*sql.Tx) error) error {
	return s.tx(ctx, op, func(tx *sql.Tx) error {
		var turn, attempt bool
		err := tx.QueryRowContext(ctx, `SELECT
			EXISTS (SELECT 1 FROM turns WHERE session_id = s.id AND state = 'running'),
			EXISTS (SELECT 1 FROM stage_attempts WHERE session_id = s.id AND state = 'running')
			FROM sessions s WHERE s.id = ?`, sessionID).Scan(&turn, &attempt)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if turn {
			return ErrTurnRunning
		}
		if attempt {
			return errors.New("a stage attempt is already running")
		}
		return change(tx)
	})
}

// Tasks возвращает задачи диалога по возрастанию ID вместе с последними
// версиями политик, включая закрытые. Нет диалога — ErrNotFound.
func (s *Store) Tasks(ctx context.Context, sessionID string) ([]Task, error) {
	if err := exists(ctx, s.db, sessionExists, sessionID); err != nil {
		return nil, fmt.Errorf("read chat tasks: %w", err)
	}
	return collect(ctx, s.db, "read chat tasks", scanTask, selectTaskWithPolicy+"ORDER BY t.id", sessionID)
}

// ActiveTask возвращает активную задачу диалога; нет активной — false и nil.
// Нет диалога — ErrNotFound.
func (s *Store) ActiveTask(ctx context.Context, sessionID string) (Task, bool, error) {
	if err := exists(ctx, s.db, sessionExists, sessionID); err != nil {
		return Task{}, false, fmt.Errorf("read active chat task: %w", err)
	}
	t, err := scanTask(s.db.QueryRowContext(ctx, selectTaskWithPolicy+"AND t.active = 1", sessionID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, nil
	}
	if err != nil {
		return Task{}, false, fmt.Errorf("read active chat task: %w", err)
	}
	return t, true, nil
}

const clearActiveTask = "UPDATE chat_tasks SET active = 0 WHERE session_id = ? AND active = 1"

// CreateTask активирует новую задачу с первой версией политики.
func (s *Store) CreateTask(ctx context.Context, sessionID, title string, p TaskPolicy) (Task, error) {
	var t Task
	err := s.mutateTasks(ctx, "create chat task", sessionID, func(tx *sql.Tx) error {
		title = strings.TrimSpace(title)
		if title == "" {
			return errors.New("task title is not set")
		}
		if _, err := tx.ExecContext(ctx, clearActiveTask, sessionID); err != nil {
			return err
		}
		t = Task{SessionID: sessionID, Title: title, Active: true, CreatedAt: s.stamp()}
		res, err := tx.ExecContext(ctx, `INSERT INTO chat_tasks (session_id, title, active, created_at)
			VALUES (?, ?, 1, ?)`, sessionID, title, formatTime(t.CreatedAt))
		if err != nil {
			return err
		}
		if t.ID, err = res.LastInsertId(); err != nil {
			return err
		}
		t.Policy, err = insertPolicy(ctx, tx, t, p, t.CreatedAt)
		return err
	})
	if err != nil {
		return Task{}, err
	}
	return t, nil
}

// SelectTask выбирает открытую задачу. Ноль снимает выбор без закрытия.
func (s *Store) SelectTask(ctx context.Context, sessionID string, taskID int64) error {
	return s.mutateTasks(ctx, "select chat task", sessionID, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, clearActiveTask, sessionID); err != nil {
			return err
		}
		if taskID == 0 {
			return nil
		}
		res, err := tx.ExecContext(ctx, `UPDATE chat_tasks SET active = 1
			WHERE session_id = ? AND id = ? AND closed_at = ''`, sessionID, taskID)
		return affected(res, err, ErrNotFound)
	})
}

// CloseTask сохраняет итоговый статус без автоматического выбора другой задачи.
func (s *Store) CloseTask(ctx context.Context, sessionID string, taskID int64, finalStatus string) error {
	return s.mutateTasks(ctx, "close chat task", sessionID, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE chat_tasks SET active = 0, closed_at = ?, final_status = ?
			WHERE session_id = ? AND id = ? AND closed_at = ''`, formatTime(s.stamp()), finalStatus, sessionID, taskID)
		return affected(res, err, ErrNotFound)
	})
}

// ReviseTask добавляет версию политики, в том числе при выключении профиля.
func (s *Store) ReviseTask(ctx context.Context, sessionID string, taskID int64, p TaskPolicy) (Task, error) {
	var t Task
	err := s.mutateTasks(ctx, "revise chat task", sessionID, func(tx *sql.Tx) error {
		var err error
		if t, err = openTask(ctx, tx, sessionID, taskID); err != nil {
			return err
		}
		t.Policy, err = insertPolicy(ctx, tx, t, p, s.stamp())
		return err
	})
	if err != nil {
		return Task{}, err
	}
	return t, nil
}

// TaskPolicies возвращает всю неизменяемую историю версий задачи от самой
// старой. Нет диалога или задачи — ErrNotFound.
func (s *Store) TaskPolicies(ctx context.Context, sessionID string, taskID int64) ([]TaskPolicy, error) {
	if err := exists(ctx, s.db, taskExists, sessionID, taskID); err != nil {
		return nil, fmt.Errorf("read chat task policies: %w", err)
	}
	return collect(ctx, s.db, "read chat task policies", scanTaskPolicy,
		`SELECT version, profile, paths, policy, created_at FROM task_policies
		WHERE session_id = ? AND task_id = ? ORDER BY version`, sessionID, taskID)
}

// TurnTask отличает ход без задачи от отсутствующего хода.
func (s *Store) TurnTask(ctx context.Context, sessionID string, turn int) (TaskRef, bool, error) {
	var ref TaskRef
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(b.task_id,0), COALESCE(b.version,0)
		FROM turns t LEFT JOIN task_turns b ON b.session_id = t.session_id AND b.turn = t.number
		WHERE t.session_id = ? AND t.number = ?`, sessionID, turn).Scan(&ref.TaskID, &ref.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskRef{}, false, ErrNotFound
	}
	if err != nil {
		return TaskRef{}, false, fmt.Errorf("read chat turn task: %w", err)
	}
	return ref, ref.Version != 0, nil
}

// StartStageAttempt начинает попытку этапа активной открытой задачи с текущей
// версией политики и включённым профилем. ID, состояние и время старта ставит
// хранилище; переданные результат и время окончания игнорируются.
func (s *Store) StartStageAttempt(ctx context.Context, a StageAttempt) (StageAttempt, error) {
	if strings.TrimSpace(a.StageID) == "" {
		return StageAttempt{}, errors.New("stage id is not set")
	}
	request, err := taskJSON(a.Request)
	if err != nil {
		return StageAttempt{}, fmt.Errorf("encode stage request: %w", err)
	}
	out := StageAttempt{
		SessionID: a.SessionID, TaskID: a.TaskID, Version: a.Version, StageID: a.StageID,
		State: "running", Request: request, Result: json.RawMessage("{}"),
	}
	err = s.tx(ctx, "start stage attempt", func(tx *sql.Tx) error {
		t, err := openTask(ctx, tx, a.SessionID, a.TaskID)
		if err != nil {
			return err
		}
		switch {
		case !t.Active:
			return errors.New("task is not active")
		case a.Version != t.Policy.Version:
			return errors.New("stage attempt version does not match the current task policy")
		case t.Policy.Profile == "":
			return errors.New("task profile is disabled")
		}
		out.StartedAt = s.stamp()
		res, err := tx.ExecContext(ctx, `INSERT INTO stage_attempts
			(session_id, task_id, version, stage_id, state, started_at, request)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			out.SessionID, out.TaskID, out.Version, out.StageID, out.State, formatTime(out.StartedAt), string(out.Request))
		if err != nil {
			return err
		}
		out.ID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return StageAttempt{}, err
	}
	return out, nil
}

// FinishStageAttempt завершает ровно один раз идущую попытку диалога одним из
// терминальных состояний. Исходный запрос сохраняется.
func (s *Store) FinishStageAttempt(ctx context.Context, sessionID string, id int64, state string, result json.RawMessage) error {
	switch state {
	case "passed", "failed", "cancelled", "timeout", "denied", "blocked", "interrupted":
	default:
		return fmt.Errorf("finish stage attempt: unexpected state %q", state)
	}
	data, err := taskJSON(result)
	if err != nil {
		return fmt.Errorf("encode stage result: %w", err)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE stage_attempts SET state = ?, ended_at = ?, result = ?
		WHERE session_id = ? AND id = ? AND state = 'running'`,
		state, formatTime(s.stamp()), string(data), sessionID, id)
	if err := affected(res, err, ErrNotFound); err != nil {
		return fmt.Errorf("finish stage attempt: %w", err)
	}
	return nil
}

func scanStageAttempt(scan func(...any) error) (StageAttempt, error) {
	var a StageAttempt
	var started, ended, request, result string
	if err := scan(&a.ID, &a.SessionID, &a.TaskID, &a.Version, &a.StageID, &a.State,
		&started, &ended, &request, &result); err != nil {
		return StageAttempt{}, err
	}
	var err error
	if a.StartedAt, err = parseTime(started); err != nil {
		return StageAttempt{}, err
	}
	if a.EndedAt, err = parseTime(ended); err != nil {
		return StageAttempt{}, err
	}
	a.Request = json.RawMessage(request)
	a.Result = json.RawMessage(result)
	return a, nil
}

// StageAttempts возвращает все попытки задачи по возрастанию ID, по всем
// версиям политики. Нет диалога или задачи — ErrNotFound.
func (s *Store) StageAttempts(ctx context.Context, sessionID string, taskID int64) ([]StageAttempt, error) {
	if err := exists(ctx, s.db, taskExists, sessionID, taskID); err != nil {
		return nil, fmt.Errorf("read stage attempts: %w", err)
	}
	return collect(ctx, s.db, "read stage attempts", scanStageAttempt,
		`SELECT id, session_id, task_id, version, stage_id, state, started_at, ended_at, request, result
		FROM stage_attempts WHERE session_id = ? AND task_id = ? ORDER BY id`, sessionID, taskID)
}

type TaskAuthor struct{ Source, Family string }

func (s *Store) TaskAuthors(ctx context.Context, id string, task int64) ([]TaskAuthor, error) {
	return collect(ctx, s.db, "read task authors", func(scan func(...any) error) (TaskAuthor, error) {
		var a TaskAuthor
		err := scan(&a.Source, &a.Family)
		return a, err
	}, `SELECT source,family FROM task_authors WHERE session_id=? AND task_id=? ORDER BY source`, id, task)
}

// Сохраняем из результата движка, не перечитывая файлы рабочей копии.
func (s *Store) SaveRunAuthors(ctx context.Context, id string, run int64, families []string) error {
	return s.tx(ctx, "record run authors", func(tx *sql.Tx) error {
		for i, f := range families {
			source := fmt.Sprintf("run %d author %d", run, i+1)
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO run_authors VALUES(?,?,?,?)`, id, run, source, f); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) AcceptRunAuthors(ctx context.Context, id string, run int64) error {
	return s.tx(ctx, "record swarm application", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE runs SET applied=1 WHERE session_id=? AND id=?", id, run); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO task_authors
 SELECT t.session_id,t.id,COALESCE(a.source,'run '||?),COALESCE(a.family,'')
 FROM chat_tasks t LEFT JOIN run_authors a ON a.session_id=t.session_id AND a.run=?
 WHERE t.session_id=? AND t.active=1`, run, run, id)
		if err != nil {
			return fmt.Errorf("record accepted authors: %w", err)
		}
		return nil
	})
}

func (s *Store) ReviewCalls(ctx context.Context, id string) ([]StageAttempt, error) {
	return collect(ctx, s.db, "read review calls", scanStageAttempt,
		`SELECT id,session_id,task_id,version,stage_id,state,started_at,ended_at,request,result
 FROM stage_attempts WHERE session_id=? AND json_extract(request,'$.Reviewer')<>'' ORDER BY id`, id)
}

// TaskWork — последняя версия копии, которую наблюдало приложение.
type TaskWork struct {
	Head, Inputs string
	External     bool
}

func (s *Store) TaskWork(ctx context.Context, id string, task int64) (TaskWork, error) {
	var v TaskWork
	err := s.db.QueryRowContext(ctx, "SELECT head,inputs,external FROM task_versions WHERE session_id=? AND task_id=?", id, task).Scan(&v.Head, &v.Inputs, &v.External)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskWork{}, nil
	}
	if err != nil {
		return v, fmt.Errorf("read task work version: %w", err)
	}
	return v, nil
}
func (s *Store) SaveTaskWork(ctx context.Context, id string, task int64, v TaskWork) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO task_versions VALUES(?,?,?,?,?) ON CONFLICT(session_id,task_id) DO UPDATE SET head=excluded.head,inputs=excluded.inputs,external=MAX(external,excluded.external)`, id, task, v.Head, v.Inputs, v.External)
	if err != nil {
		return fmt.Errorf("record task work version: %w", err)
	}
	return nil
}

// RecordContinuation сохраняет автора возобновлённого цикла до первого запроса.
// Карточки, не менявшие семейство, не создают повторных записей.
func (s *Store) RecordContinuation(ctx context.Context, id string, turn int, family string) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO task_authors
 SELECT b.session_id,b.task_id,'turn '||b.turn||' continuation '||?,?
 FROM task_turns b WHERE b.session_id=? AND b.turn=? AND NOT EXISTS (
 SELECT 1 FROM task_authors a WHERE a.session_id=b.session_id AND a.task_id=b.task_id
 AND a.source='turn '||b.turn AND a.family=?)`, family, family, id, turn, family)
	if err != nil {
		return fmt.Errorf("record resumed turn author: %w", err)
	}
	return nil
}
