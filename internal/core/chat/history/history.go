// Package history — хранилище диалогов приложения: файл sessions.db
// (add-gui, design §3.1). Зависит только от стандартной библиотеки и драйвера
// modernc.org/sqlite.
package history

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// SchemaVersion — версия схемы, которую знает эта версия приложения.
const SchemaVersion = 21 // 2 — agents; 3 — actions, reverts, reverted_by у messages и compactions; 4 — runs; 5 — ui_state, tool_id у actions; 6 — claude_links, модель и платность ходов, учёт сжатий; 7 — images; 8 — permissions у sessions; 9 — toolchain и trial у runs; 10 — usage у runs; 11 — источник прогона, 12 — рабочие копии диалогов; 13 — попытки модели; 14 — задачи и этапы; 15 — авторы задачи; 16 — фактически вложенные скиллы; 17 — резерв автора тестов; 18 — ведение change, 19 — локальные попытки, 20 — усилие чата, 21 — ревью планов

var (
	// ErrSchemaTooNew — файл создан более новой версией приложения.
	ErrSchemaTooNew = errors.New("chat history was created by a newer version of the application")
	// ErrNotFound — нет такого диалога, хода, сообщения или открытой карточки.
	ErrNotFound = errors.New("not found in chat history")
	// ErrTurnRunning — в диалоге уже идёт ход.
	ErrTurnRunning = errors.New("a turn is already running")
	// ErrTurnNotRunning — ход уже закончен или его нет.
	ErrTurnNotRunning = errors.New("the turn is not running")
)

// titleRunes — предел названия, взятого из сообщения.
const titleRunes = 80

// timeLayout — время фиксированной ширины (UTC): порядок строк совпадает с хронологическим.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// Session — диалог.
type Session struct {
	Carry *CarryProgress `json:",omitempty"`
	// CopyRemoved вычисляется при чтении. Отсутствие копии не означает её удаление.
	CopyRemoved bool `json:",omitempty"`
	ID          string
	Repo        string
	Title       string
	Model       string
	Effort      string `json:",omitempty"`
	Mode        string
	// Permissions — режим разрешений: ask, allow, deny, sandbox (chat-permissions);
	// пусто при создании — ask.
	Permissions string
	Slider      string
	Draft       string
	ParentID    string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// TurnState — состояние хода.
type TurnState string

const (
	TurnRunning     TurnState = "running"
	TurnDone        TurnState = "done"
	TurnLimit       TurnState = "limit"
	TurnStopped     TurnState = "stopped"
	TurnFailed      TurnState = "failed"
	TurnInterrupted TurnState = "interrupted"
)

// Turn — ход диалога; EndedAt нулевое, пока ход идёт.
type Turn struct {
	SessionID string
	Number    int
	State     TurnState
	Reason    string
	StartedAt time.Time
	EndedAt   time.Time
	Model     string // профиль, с которым ход начался; "" — до схемы 6
	Paid      bool   // профиль платный
}

// InjectedSkill — источник тела, добавленного ядром, без самого текста.
type InjectedSkill struct{ Name, Dir string }

// Message — сообщение; Content — строка или массив блоков, как у модели.
type Message struct {
	Selection    *LocalAttempt   `json:"-"` // только при записи исходного сообщения
	Injected     []InjectedSkill `json:"-"`
	ID           int64
	SessionID    string
	Turn         int
	Role         string
	Content      json.RawMessage
	Model        string
	InputTokens  int
	CachedTokens int
	OutputTokens int
	CreatedAt    time.Time
	// RevertedBy — откат, убравший сообщение из контекста и ленты; 0 — не убрано.
	RevertedBy int64
}

// PendingKind — вид карточки, ждущей человека.
type PendingKind string

const (
	PendingQuestion PendingKind = "question"
	PendingCommand  PendingKind = "command"
	PendingSwarm    PendingKind = "swarm"
	// PendingFetch — чтение страницы по адресу, составленному моделью (chat-web).
	PendingFetch PendingKind = "fetch"
)

// Pending — карточка, ждущая человека.
type Pending struct {
	ID        int64
	SessionID string
	Turn      int
	Kind      PendingKind
	Payload   json.RawMessage
	CreatedAt time.Time
}

// Compaction — сжатие: Content заменяет для модели сообщения до UpTo включительно.
type Compaction struct {
	ID        int64
	SessionID string
	UpTo      int64
	Content   json.RawMessage
	CreatedAt time.Time
	// RevertedBy — откат диалога к сообщению не позже UpTo: сжатие содержит убранное.
	RevertedBy int64
	// Model, Paid — кто сделал сводку; "" — сводки не было или до схемы 6.
	Model string
	Paid  bool
	// Manual — сжатие по кнопке, а не внутри хода: платное считается ходом.
	Manual       bool
	InputTokens  int // вход сводки вместе с кэшем
	OutputTokens int
}

// Store — открытое хранилище; методы можно звать из разных горутин.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// DefaultPath возвращает путь к файлу: непустая FIBE_SESSIONS — она;
// иначе <home>/.local/share/fibe/sessions.db.
func DefaultPath() (string, error) {
	if p := os.Getenv("FIBE_SESSIONS"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "fibe", "sessions.db"), nil
}

// migrations — шаги схемы: шаг i переводит базу из версии i в i+1.
var migrations = [SchemaVersion]string{`
CREATE TABLE sessions (
	id TEXT PRIMARY KEY,
	repo TEXT NOT NULL,
	title TEXT NOT NULL,
	title_search TEXT NOT NULL,
	model TEXT NOT NULL,
	mode TEXT NOT NULL,
	slider TEXT NOT NULL,
	draft TEXT NOT NULL,
	parent_id TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE turns (
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	number INTEGER NOT NULL,
	state TEXT NOT NULL,
	reason TEXT NOT NULL,
	started_at TEXT NOT NULL,
	ended_at TEXT NOT NULL,
	PRIMARY KEY (session_id, number)
);
CREATE TABLE messages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	turn INTEGER NOT NULL,
	role TEXT NOT NULL,
	content TEXT NOT NULL,
	search TEXT NOT NULL,
	model TEXT NOT NULL,
	input_tokens INTEGER NOT NULL,
	cached_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	FOREIGN KEY (session_id, turn) REFERENCES turns(session_id, number) ON DELETE CASCADE
);
CREATE INDEX idx_messages_session ON messages(session_id, turn);
CREATE TABLE pending (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	turn INTEGER NOT NULL,
	kind TEXT NOT NULL,
	payload TEXT NOT NULL,
	open INTEGER NOT NULL,
	answer TEXT NOT NULL,
	created_at TEXT NOT NULL,
	resolved_at TEXT NOT NULL,
	FOREIGN KEY (session_id, turn) REFERENCES turns(session_id, number) ON DELETE CASCADE
);
CREATE INDEX idx_pending_session ON pending(session_id, turn);
CREATE TABLE compactions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	up_to INTEGER NOT NULL,
	content TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX idx_compactions_session ON compactions(session_id);
`, `
CREATE TABLE agents (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL,
	turn INTEGER NOT NULL,
	role TEXT NOT NULL,
	title TEXT NOT NULL,
	prompt TEXT NOT NULL,
	model TEXT NOT NULL,
	state TEXT NOT NULL,
	result TEXT NOT NULL,
	context_used INTEGER NOT NULL,
	window INTEGER NOT NULL,
	input_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	transcript TEXT NOT NULL,
	started_at TEXT NOT NULL,
	ended_at TEXT NOT NULL,
	FOREIGN KEY (session_id, turn) REFERENCES turns(session_id, number) ON DELETE CASCADE
);
CREATE INDEX idx_agents_session ON agents(session_id, turn);
`, `
ALTER TABLE messages ADD COLUMN reverted_by INTEGER NOT NULL DEFAULT 0;
ALTER TABLE compactions ADD COLUMN reverted_by INTEGER NOT NULL DEFAULT 0;
CREATE TABLE actions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	turn INTEGER NOT NULL,
	message INTEGER NOT NULL,
	tool TEXT NOT NULL,
	before TEXT NOT NULL,
	after TEXT NOT NULL,
	head TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX idx_actions_session ON actions(session_id, message);
CREATE TABLE reverts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	message INTEGER NOT NULL,
	kind TEXT NOT NULL,
	before TEXT NOT NULL,
	after TEXT NOT NULL,
	paths TEXT NOT NULL,
	state TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE INDEX idx_reverts_session ON reverts(session_id);
`, `
CREATE TABLE runs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	card INTEGER NOT NULL,
	task TEXT NOT NULL,
	reason TEXT NOT NULL,
	slider TEXT NOT NULL,
	base TEXT NOT NULL,
	dirty TEXT NOT NULL,
	state TEXT NOT NULL,
	task_id TEXT NOT NULL,
	status TEXT NOT NULL,
	run_dir TEXT NOT NULL,
	error TEXT NOT NULL,
	paid_calls INTEGER NOT NULL,
	noted INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	queued_at TEXT NOT NULL,
	started_at TEXT NOT NULL,
	ended_at TEXT NOT NULL
);
CREATE INDEX idx_runs_session ON runs(session_id);
CREATE INDEX idx_runs_state ON runs(state);
`, `
CREATE TABLE ui_state (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
ALTER TABLE actions ADD COLUMN tool_id TEXT NOT NULL DEFAULT '';
`, `
CREATE TABLE claude_links (
	session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
	claude_id TEXT NOT NULL,
	model TEXT NOT NULL,
	prompt TEXT NOT NULL,
	synced INTEGER NOT NULL,
	reverts INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL
);
ALTER TABLE turns ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE turns ADD COLUMN paid INTEGER NOT NULL DEFAULT 0;
ALTER TABLE compactions ADD COLUMN model TEXT NOT NULL DEFAULT '';
ALTER TABLE compactions ADD COLUMN paid INTEGER NOT NULL DEFAULT 0;
ALTER TABLE compactions ADD COLUMN manual INTEGER NOT NULL DEFAULT 0;
ALTER TABLE compactions ADD COLUMN input_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE compactions ADD COLUMN output_tokens INTEGER NOT NULL DEFAULT 0;
`, `
CREATE TABLE IF NOT EXISTS images (
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	id TEXT NOT NULL,
	media_type TEXT NOT NULL,
	data BLOB NOT NULL,
	PRIMARY KEY (session_id, id)
);
`, `
ALTER TABLE sessions ADD COLUMN permissions TEXT NOT NULL DEFAULT 'ask';
`, `
ALTER TABLE runs ADD COLUMN toolchain TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN trial TEXT NOT NULL DEFAULT '';
`, `
ALTER TABLE runs ADD COLUMN usage TEXT NOT NULL DEFAULT '';
`, `
ALTER TABLE runs ADD COLUMN from_model INTEGER NOT NULL DEFAULT 0;
UPDATE runs SET from_model = 1 WHERE card <> 0;
UPDATE runs SET card = 0 WHERE card = -1;
`, `
CREATE TABLE IF NOT EXISTS session_trees (
 session TEXT PRIMARY KEY, path TEXT UNIQUE NOT NULL,
 project TEXT NOT NULL, version INTEGER NOT NULL, data BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS session_trees_root ON session_trees(json_extract(CAST(data AS TEXT),'$.Root'));
`, `
CREATE TABLE IF NOT EXISTS usage_attempts (
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 key TEXT NOT NULL, run_id INTEGER NOT NULL DEFAULT 0,
 owner TEXT NOT NULL, role TEXT NOT NULL, model TEXT NOT NULL, band TEXT NOT NULL,
 state TEXT NOT NULL, observations TEXT NOT NULL, gaps TEXT NOT NULL,
 PRIMARY KEY(session_id,key)
);
`, `
CREATE TABLE IF NOT EXISTS chat_tasks (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 title TEXT NOT NULL, active INTEGER NOT NULL CHECK (active IN (0,1)),
 created_at TEXT NOT NULL, closed_at TEXT NOT NULL DEFAULT '',
 final_status TEXT NOT NULL DEFAULT '',
 UNIQUE (session_id,id),
 CHECK (active = 0 OR closed_at = '')
);
CREATE UNIQUE INDEX IF NOT EXISTS chat_tasks_active ON chat_tasks(session_id) WHERE active = 1;
CREATE TABLE IF NOT EXISTS task_policies (
 session_id TEXT NOT NULL, task_id INTEGER NOT NULL, version INTEGER NOT NULL CHECK (version > 0),
 profile TEXT NOT NULL, paths TEXT NOT NULL, policy TEXT NOT NULL, created_at TEXT NOT NULL,
 PRIMARY KEY (session_id,task_id,version),
 FOREIGN KEY (session_id,task_id) REFERENCES chat_tasks(session_id,id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS task_turns (
 session_id TEXT NOT NULL, turn INTEGER NOT NULL, task_id INTEGER NOT NULL, version INTEGER NOT NULL,
 PRIMARY KEY (session_id,turn),
 FOREIGN KEY (session_id,turn) REFERENCES turns(session_id,number) ON DELETE CASCADE,
 FOREIGN KEY (session_id,task_id,version) REFERENCES task_policies(session_id,task_id,version) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS stage_attempts (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 session_id TEXT NOT NULL, task_id INTEGER NOT NULL, version INTEGER NOT NULL,
 stage_id TEXT NOT NULL, state TEXT NOT NULL, started_at TEXT NOT NULL, ended_at TEXT NOT NULL DEFAULT '',
 request TEXT NOT NULL, result TEXT NOT NULL DEFAULT '{}',
 FOREIGN KEY (session_id,task_id,version) REFERENCES task_policies(session_id,task_id,version) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS stage_attempts_task ON stage_attempts(session_id,task_id,version,id);
`, `
CREATE TABLE IF NOT EXISTS task_authors (
 session_id TEXT NOT NULL, task_id INTEGER NOT NULL, source TEXT NOT NULL, family TEXT NOT NULL,
 PRIMARY KEY(session_id,task_id,source),
 FOREIGN KEY(session_id,task_id) REFERENCES chat_tasks(session_id,id) ON DELETE CASCADE
);
INSERT OR IGNORE INTO task_authors SELECT session_id,task_id,'turn '||turn,'' FROM task_turns;
CREATE TABLE IF NOT EXISTS task_versions (
 session_id TEXT NOT NULL,task_id INTEGER NOT NULL,head TEXT NOT NULL,inputs TEXT NOT NULL,external INTEGER NOT NULL,
 PRIMARY KEY(session_id,task_id),
 FOREIGN KEY(session_id,task_id) REFERENCES chat_tasks(session_id,id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS run_authors (
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, run INTEGER NOT NULL,
 source TEXT NOT NULL, family TEXT NOT NULL, PRIMARY KEY(session_id,run,source)
);
`, `
CREATE TABLE IF NOT EXISTS message_skills (
 message_id INTEGER PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
 skills TEXT NOT NULL
);
`, `
ALTER TABLE runs ADD COLUMN reserve_model TEXT NOT NULL DEFAULT '';
`, `
CREATE TABLE IF NOT EXISTS transfers (
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, data BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS cleanup (
 session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE, data BLOB NOT NULL
);
`, `
CREATE TABLE IF NOT EXISTS local_attempts (
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 turn INTEGER NOT NULL, data TEXT NOT NULL, PRIMARY KEY(session_id,turn)
);
`, `
ALTER TABLE sessions ADD COLUMN effort TEXT NOT NULL DEFAULT '';
`, `
CREATE TABLE IF NOT EXISTS spec_reviews (
 session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
 change_name TEXT NOT NULL, revision INTEGER NOT NULL, data TEXT NOT NULL,
 PRIMARY KEY(session_id,change_name)
);
`}

// createMu упорядочивает создание файла в процессе: закрытие своего дескриптора
// сняло бы блокировки SQLite с уже открытой базы.
var createMu sync.Mutex

// ensureFile создаёт файл с правами 0600, если его нет; существующий не открывает.
func ensureFile(path string) error {
	createMu.Lock()
	defer createMu.Unlock()
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check chat history file: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create chat history file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("create chat history file: %w", err)
	}
	return nil
}

// Open открывает хранилище, создавая файл и доводя схему до SchemaVersion.
// База более новой версии не меняется. now nil — time.Now.
func Open(ctx context.Context, path string, now func() time.Time) (*Store, error) {
	if path == "" {
		return nil, errors.New("chat history path is not set")
	}
	if now == nil {
		now = time.Now
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create chat history directory: %w", err)
	}
	if err := ensureFile(path); err != nil {
		return nil, err
	}
	// Путь экранирован: ?, # и % в нём не должны стать параметрами URI.
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() +
		"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=secure_delete(1)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open chat history: %w", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, now: now}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close закрывает базу.
func (s *Store) Close() error { return s.db.Close() }

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// version читает версию схемы и отказывает на более новой.
func version(ctx context.Context, q queryer) (int, error) {
	var v int
	if err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return 0, fmt.Errorf("read chat history version: %w", err)
	}
	if v > SchemaVersion {
		return 0, fmt.Errorf("%w: schema version %d, this version knows %d", ErrSchemaTooNew, v, SchemaVersion)
	}
	return v, nil
}

func (s *Store) migrate(ctx context.Context) error {
	if v, err := version(ctx, s.db); err != nil || v == SchemaVersion {
		return err
	}
	return s.tx(ctx, "migrate chat history", func(tx *sql.Tx) error {
		// Версия перечитывается под блокировкой: базу мог обновить другой процесс.
		v, err := version(ctx, tx)
		if err != nil {
			return err
		}
		for ; v < SchemaVersion; v++ {
			if v == 17 {
				if err := migrateFollow(ctx, tx); err != nil {
					return fmt.Errorf("step 18: %w", err)
				}
			}
			if _, err := tx.ExecContext(ctx, migrations[v]); err != nil {
				return fmt.Errorf("step %d: %w", v+1, err)
			}
		}
		_, err = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion))
		return err
	})
}

// tx выполняет fn в одной транзакции; what — действие для текста ошибки.
func (s *Store) tx(ctx context.Context, what string, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("%s: %w", what, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

func formatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

// parseTime разбирает время базы; пустая строка — нулевое время.
func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse(timeLayout, s)
}

// stamp возвращает текущее время в том виде, в каком оно вернётся из базы.
func (s *Store) stamp() time.Time { return s.now().UTC().Round(0) }

// affected превращает изменение нуля строк в ошибку missing.
func affected(res sql.Result, err, missing error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return missing
	}
	return nil
}

// touch ставит время последнего изменения диалога; нет диалога — ErrNotFound.
func touch(ctx context.Context, tx *sql.Tx, id string, at time.Time) error {
	res, err := tx.ExecContext(ctx, "UPDATE sessions SET updated_at = ? WHERE id = ?", formatTime(at), id)
	return affected(res, err, ErrNotFound)
}

// exists возвращает ErrNotFound, если запрос не нашёл строки.
func exists(ctx context.Context, q queryer, query string, args ...any) error {
	var one int
	err := q.QueryRowContext(ctx, query, args...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

const (
	sessionExists = "SELECT 1 FROM sessions WHERE id = ?"
	turnExists    = "SELECT 1 FROM turns WHERE session_id = ? AND number = ?"
)

// CreateSession создаёт диалог; ID и времена ставит хранилище.
func (s *Store) CreateSession(ctx context.Context, in Session) (Session, error) {
	in, err := s.newSession(in)
	if err == nil {
		err = insertSession(ctx, s.db, in)
	}
	if err != nil {
		return Session{}, fmt.Errorf("create chat session: %w", err)
	}
	return in, nil
}

// ForkSession создаёт диалог in, ответвлённый от from: ParentID — from, в нём копии
// сообщений from с id меньше before, не убранных откатом, и их ходов.
func (s *Store) ForkSession(ctx context.Context, from string, before int64, in Session) (Session, error) {
	in.ParentID = from
	in, err := s.newSession(in)
	if err != nil {
		return Session{}, fmt.Errorf("fork chat session: %w", err)
	}
	err = s.tx(ctx, "fork chat session", func(tx *sql.Tx) error {
		if err := exists(ctx, tx, sessionExists, from); err != nil {
			return err
		}
		if err := insertSession(ctx, tx, in); err != nil {
			return err
		}
		const kept = "FROM messages WHERE session_id = ? AND id < ? AND reverted_by = 0"
		if _, err := tx.ExecContext(ctx, `INSERT INTO turns (session_id, number, state, reason, started_at, ended_at, model, paid)
			SELECT ?, number, state, reason, started_at, ended_at, model, paid FROM turns
			WHERE session_id = ? AND number IN (SELECT turn `+kept+`)`, in.ID, from, from, before); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO messages
			(session_id, turn, role, content, search, model, input_tokens, cached_tokens, output_tokens, created_at)
			SELECT ?, turn, role, content, search, model, input_tokens, cached_tokens, output_tokens, created_at `+kept+` ORDER BY id`,
			in.ID, from, before); err != nil {
			return err
		}
		// Номера сообщений меняются, порядок сохранённых сообщений — нет.
		if _, err := tx.ExecContext(ctx, `WITH
 src AS (SELECT id,row_number() OVER(ORDER BY id) AS pos `+kept+`),
 dst AS (SELECT id,row_number() OVER(ORDER BY id) AS pos FROM messages WHERE session_id=?)
 INSERT INTO message_skills SELECT dst.id,s.skills FROM src
 JOIN dst USING(pos) JOIN message_skills s ON s.message_id=src.id`, from, before, in.ID); err != nil {
			return err
		}
		// Картинки ссылками из сообщений: данные копируются, чтобы ответвление
		// пережило удаление исходного диалога.
		_, err := tx.ExecContext(ctx, `INSERT INTO images (session_id, id, media_type, data)
			SELECT ?, id, media_type, data FROM images WHERE session_id = ?`, in.ID, from)
		return err
	})
	if err != nil {
		return Session{}, err
	}
	return in, nil
}

// newSession проверяет диалог и ставит ему ID и времена.
func (s *Store) newSession(in Session) (Session, error) {
	if in.Repo == "" {
		return Session{}, errors.New("repository is not set")
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return Session{}, err
	}
	in.ID = hex.EncodeToString(raw)
	in.CopyRemoved = false
	in.Carry = nil
	in.Title = strings.TrimSpace(in.Title)
	if in.Permissions == "" {
		in.Permissions = "ask"
	}
	in.CreatedAt = s.stamp()
	in.UpdatedAt = in.CreatedAt
	return in, nil
}

func insertSession(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, in Session) error {
	_, err := db.ExecContext(ctx, `INSERT INTO sessions
		(id, repo, title, title_search, model, mode, permissions, slider, draft, parent_id, created_at, updated_at, effort)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		in.ID, in.Repo, in.Title, strings.ToLower(in.Title), in.Model, in.Mode, in.Permissions, in.Slider, in.Draft, in.ParentID,
		formatTime(in.CreatedAt), formatTime(in.UpdatedAt), in.Effort)
	return err
}

// CarryProgress содержит только данные для индикатора в истории.
type CarryProgress struct {
	NeedsDecision bool `json:",omitempty"`
	State         string
	Closed, Total int
}

const selectSessions = `SELECT id, repo, title, model, mode, permissions, slider, draft, parent_id, created_at, updated_at, effort,
 EXISTS (SELECT 1 FROM session_trees t WHERE t.session=s.id AND json_extract(CAST(t.data AS TEXT),'$.State')='removed'), follow,
 CASE WHEN follow <> '' THEN EXISTS (SELECT 1 FROM pending p WHERE p.session_id=s.id AND p.open=1)
 OR EXISTS (SELECT 1 FROM runs r WHERE r.session_id=s.id AND r.state='proposed') ELSE 0 END
 FROM sessions s `

func scanSession(scan func(...any) error) (Session, error) {
	var x Session
	var created, updated, follow string
	var pending bool
	err := scan(&x.ID, &x.Repo, &x.Title, &x.Model, &x.Mode, &x.Permissions, &x.Slider, &x.Draft, &x.ParentID, &created, &updated, &x.Effort, &x.CopyRemoved, &follow, &pending)
	if err == nil && follow != "" {
		var f Follow
		if err := json.Unmarshal([]byte(follow), &f); err != nil {
			// Полное чтение Follow вернёт ошибку при открытии самого чата.
			x.Carry = &CarryProgress{State: "unknown"}
		} else if f.State != "" {
			x.Carry = &CarryProgress{State: f.State, Closed: f.Closed, Total: f.Total, NeedsDecision: pending}
		}
	}
	if err != nil {
		return Session{}, err
	}
	if x.CreatedAt, err = parseTime(created); err != nil {
		return Session{}, err
	}
	x.UpdatedAt, err = parseTime(updated)
	return x, err
}

// Session возвращает диалог по id.
func (s *Store) Session(ctx context.Context, id string) (Session, error) {
	x, err := scanSession(s.db.QueryRowContext(ctx, selectSessions+"WHERE id = ?", id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("read chat session %q: %w", id, err)
	}
	return x, nil
}

// Sessions возвращает диалоги от недавних к давним: repo "" — всех проектов,
// query — вхождение в название или текст сообщений без учёта регистра.
func (s *Store) Sessions(ctx context.Context, repo, query string) ([]Session, error) {
	// LIKE не подходит: SQLite не знает регистра кириллицы.
	q := strings.ToLower(strings.TrimSpace(query))
	return collect(ctx, s.db, "list chat sessions", scanSession, selectSessions+`
		WHERE (?1 = '' OR repo = ?1)
		  AND (?2 = '' OR instr(title_search, ?2) > 0
		       OR EXISTS (SELECT 1 FROM messages m WHERE m.session_id = s.id AND instr(m.search, ?2) > 0))
		ORDER BY updated_at DESC, rowid DESC`, repo, q)
}

// collect читает все строки запроса.
func collect[T any](ctx context.Context, db *sql.DB, what string, scan func(func(...any) error) (T, error), query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		x, err := scan(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return out, nil
}

// ReplaceSessionMode меняет только режим диалогов, сохраняя порядок истории.
func (s *Store) ReplaceSessionMode(ctx context.Context, from, to string) error {
	if _, err := s.db.ExecContext(ctx, "UPDATE sessions SET mode = ? WHERE mode = ?", to, from); err != nil {
		return fmt.Errorf("replace chat session mode: %w", err)
	}
	return nil
}

// UpdateSession записывает название, модель, режим, режим разрешений, ползунок и
// черновик; место в списке не меняется. Пустые название и режим разрешений
// оставляют прежние.
func (s *Store) UpdateSession(ctx context.Context, in Session) error {
	title := strings.TrimSpace(in.Title)
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET
		title = CASE WHEN ?1 = '' THEN title ELSE ?1 END,
		title_search = CASE WHEN ?1 = '' THEN title_search ELSE ?2 END,
		model = ?3, effort = ?9, mode = ?4, slider = ?5, draft = ?6,
		permissions = CASE WHEN ?8 = '' THEN permissions ELSE ?8 END WHERE id = ?7`,
		title, strings.ToLower(title), in.Model, in.Mode, in.Slider, in.Draft, in.ID, in.Permissions, in.Effort)
	if err := affected(res, err, ErrNotFound); err != nil {
		return fmt.Errorf("update chat session %q: %w", in.ID, err)
	}
	return nil
}

// DeleteSession удаляет диалог со всеми его записями.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", id)
	if err := affected(res, err, ErrNotFound); err != nil {
		return fmt.Errorf("delete chat session %q: %w", id, err)
	}
	return nil
}

// StartTurn начинает следующий ход диалога.
func (s *Store) StartTurn(ctx context.Context, sessionID, model string, paid bool) (Turn, error) {
	return s.StartTurnWithFamily(ctx, sessionID, model, paid, "")
}

// StartTurnWithFamily сохраняет семейство до возможной смены профиля.
func (s *Store) StartTurnWithFamily(ctx context.Context, sessionID, model string, paid bool, family string) (Turn, error) {
	return s.StartTurnFollow(ctx, sessionID, model, paid, family, nil)
}
func (s *Store) StartTurnFollow(ctx context.Context, sessionID, model string, paid bool, family string, f *Follow) (Turn, error) {
	t := Turn{SessionID: sessionID, State: TurnRunning, StartedAt: s.stamp(), Model: model, Paid: paid}
	err := s.tx(ctx, "start chat turn", func(tx *sql.Tx) error {
		if err := touch(ctx, tx, sessionID, t.StartedAt); err != nil {
			return err
		}
		var running int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(number), 0) + 1, COALESCE(SUM(state = 'running'), 0)
			FROM turns WHERE session_id = ?`, sessionID).Scan(&t.Number, &running); err != nil {
			return err
		}
		if running > 0 {
			return ErrTurnRunning
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO turns (session_id, number, state, reason, started_at, ended_at, model, paid)
			VALUES (?,?,?,'',?,'',?,?)`, sessionID, t.Number, t.State, formatTime(t.StartedAt), model, paid)
		if err != nil {
			return err
		}
		if f != nil {
			if err = saveFollow(ctx, tx, sessionID, *f); err != nil {
				return err
			}

		}
		// Версию фиксируем в той же транзакции. Без активной задачи строк нет.
		_, err = tx.ExecContext(ctx, `INSERT INTO task_turns (session_id, turn, task_id, version)
			SELECT t.session_id, ?, t.id, (SELECT MAX(version) FROM task_policies
				WHERE session_id = t.session_id AND task_id = t.id)
			FROM chat_tasks t WHERE t.session_id = ? AND t.active = 1`, t.Number, sessionID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO task_authors SELECT session_id,task_id,'turn '||turn,? FROM task_turns WHERE session_id=? AND turn=?`, family, sessionID, t.Number)
		return err
	})
	if err != nil {
		return Turn{}, err
	}
	return t, nil
}

// FinishTurn заканчивает идущий ход и закрывает его открытые карточки.
func (s *Store) FinishTurn(ctx context.Context, sessionID string, number int, state TurnState, reason string) error {
	switch state {
	case TurnDone, TurnLimit, TurnStopped, TurnFailed, TurnInterrupted:
	default:
		return fmt.Errorf("finish chat turn: unexpected state %q", state)
	}
	return s.tx(ctx, "finish chat turn", func(tx *sql.Tx) error {
		return finish(ctx, tx, sessionID, number, state, reason, formatTime(s.stamp()))
	})
}

func finish(ctx context.Context, tx *sql.Tx, sessionID string, number int, state TurnState, reason, at string) error {
	res, err := tx.ExecContext(ctx, `UPDATE turns SET state = ?, reason = ?, ended_at = ?
		WHERE session_id = ? AND number = ? AND state = 'running'`, state, reason, at, sessionID, number)
	if err := affected(res, err, ErrTurnNotRunning); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE pending SET open = 0, resolved_at = ?
		WHERE session_id = ? AND turn = ? AND open = 1`, at, sessionID, number)
	return err
}

// Recover вызывается один раз при запуске: ходы, оборванные вместе с приложением,
// становятся прерванными. Ход с открытым вопросом или карточкой роя ждёт человека
// и остаётся идущим. Прогон роя сам не продолжается (recoverRuns).
func (s *Store) Recover(ctx context.Context) (int, error) {
	count := 0
	err := s.tx(ctx, "recover chat turns", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE local_attempts SET data=json_set(data,'$.State','interrupted','$.Error',
 CASE WHEN json_extract(data,'$.ChatFallback')=1 OR json_extract(data,'$.State')='chat'
 THEN 'application restarted before chat delivery' ELSE 'application restarted during local work' END) WHERE json_extract(data,'$.State') IN ('selecting','queued','working','checking') OR (json_extract(data,'$.State')='chat' AND coalesce(json_extract(data,'$.MessageID'),0)=0)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET follow=json_set(follow,'$.State','paused','$.Code','restarted','$.Reason','application restarted, review changes before resuming','$.Waiting','') WHERE CASE WHEN json_valid(follow) THEN json_extract(follow,'$.State')='active' ELSE 0 END`); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT session_id, number FROM turns t WHERE state = 'running'
			AND NOT EXISTS (SELECT 1 FROM pending p WHERE p.session_id = t.session_id AND p.turn = t.number
				AND p.open = 1 AND p.kind IN ('question', 'swarm')
				AND COALESCE(json_extract(p.payload, '$.openfibe_remote'),0) = 0)`)
		if err != nil {
			return err
		}
		defer rows.Close()
		var broken []Turn
		for rows.Next() {
			var t Turn
			if err := rows.Scan(&t.SessionID, &t.Number); err != nil {
				return err
			}
			broken = append(broken, t)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		at := formatTime(s.stamp())
		for _, t := range broken {
			if err := finish(ctx, tx, t.SessionID, t.Number, TurnInterrupted, "", at); err != nil {
				return err
			}
		}
		count = len(broken)
		// Агент не переживает приложение, даже если его ход ждёт человека.
		if _, err := tx.ExecContext(ctx, "UPDATE agents SET state = 'interrupted', ended_at = ? WHERE state = 'running'", at); err != nil {
			return err
		}
		// Незаконченный этап прерван, даже если ход ждёт ответа на вопрос.
		if _, err := tx.ExecContext(ctx, "UPDATE stage_attempts SET state = 'interrupted', ended_at = ? WHERE state = 'running'", at); err != nil {
			return err
		}
		if err := recoverSpecReviews(ctx, tx); err != nil {
			return err
		}
		if err := recoverUsageAttempts(ctx, tx); err != nil {
			return err
		}
		return recoverRuns(ctx, tx, at)
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// Turns возвращает ходы диалога по порядку.
func (s *Store) Turns(ctx context.Context, sessionID string) ([]Turn, error) {
	if err := exists(ctx, s.db, sessionExists, sessionID); err != nil {
		return nil, fmt.Errorf("read chat turns: %w", err)
	}
	return collect(ctx, s.db, "read chat turns", func(scan func(...any) error) (Turn, error) {
		var t Turn
		var started, ended string
		err := scan(&t.SessionID, &t.Number, &t.State, &t.Reason, &started, &ended, &t.Model, &t.Paid)
		if err != nil {
			return Turn{}, err
		}
		if t.StartedAt, err = parseTime(started); err != nil {
			return Turn{}, err
		}
		t.EndedAt, err = parseTime(ended)
		return t, err
	}, `SELECT session_id, number, state, reason, started_at, ended_at, model, paid FROM turns
		WHERE session_id = ? ORDER BY number`, sessionID)
}

// messageTexts возвращает тексты сообщения для названия и поиска: строку целиком или блоки text.
func messageTexts(content json.RawMessage) ([]string, error) {
	var text *string
	if err := json.Unmarshal(content, &text); err == nil && text != nil {
		return []string{*text}, nil
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(content, &blocks); err != nil {
		return nil, fmt.Errorf("message content: %w", err)
	}
	if blocks == nil {
		return nil, errors.New("message content is neither a string nor an array of blocks")
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return parts, nil
}

// titleFrom делает название из первого непустого текста сообщения.
func titleFrom(texts []string) string {
	for _, text := range texts {
		r := []rune(strings.Join(strings.Fields(text), " "))
		if len(r) > titleRunes {
			return string(r[:titleRunes]) + "…"
		}
		if len(r) > 0 {
			return string(r)
		}
	}
	return ""
}

// AppendMessage дописывает сообщение хода; первое сообщение пользователя с текстом
// даёт название диалогу без названия.
func (s *Store) AppendMessage(ctx context.Context, m Message) (Message, error) {
	err := s.tx(ctx, "append chat message", func(tx *sql.Tx) error { return s.insertMessage(ctx, tx, &m) })
	if err != nil {
		return Message{}, err
	}
	return m, nil
}

// AppendTurnInput фиксирует вход хода вместе с доставкой итогов. Сбой любой
// вставки оставляет очередь и поручение доступными для повторной отправки.
func (s *Store) AppendTurnInput(ctx context.Context, id string, turn int, input []Message, noted []int64, f *Follow) ([]Message, error) {
	if len(input) == 0 {
		return nil, errors.New("missing turn input")
	}
	saved := append([]Message(nil), input...)
	err := s.tx(ctx, "save turn input", func(tx *sql.Tx) error {
		for i := range saved {
			saved[i].SessionID, saved[i].Turn = id, turn
			if err := s.insertMessage(ctx, tx, &saved[i]); err != nil {
				return err
			}
			if choice := saved[i].Selection; choice != nil {
				res, err := tx.ExecContext(ctx, "UPDATE local_attempts SET data=json_set(data,'$.MessageID',?,'$.State','chat') WHERE session_id=? AND turn=?", saved[i].ID, id, choice.SelectionID)
				if err := affected(res, err, ErrNotFound); err != nil {
					return err
				}
			}
		}
		for _, runID := range noted {
			res, err := tx.ExecContext(ctx, "UPDATE runs SET noted=1 WHERE session_id=? AND id=?", id, runID)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return errors.Join(err, ErrNotFound)
			}
		}
		if f != nil {
			return saveFollow(ctx, tx, id, *f)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

func (s *Store) insertMessage(ctx context.Context, tx *sql.Tx, m *Message) error {
	if m.Role != "user" && m.Role != "assistant" {
		return fmt.Errorf("unexpected role %q", m.Role)
	}
	texts, err := messageTexts(m.Content)
	if err != nil {
		return err
	}
	m.CreatedAt = s.stamp()
	if err := exists(ctx, tx, turnExists, m.SessionID, m.Turn); err != nil {
		return err
	}
	if err := touch(ctx, tx, m.SessionID, m.CreatedAt); err != nil {
		return err
	}
	if title := titleFrom(texts); m.Role == "user" && title != "" {
		if _, err := tx.ExecContext(ctx, "UPDATE sessions SET title = ?, title_search = ? WHERE id = ? AND title = ''",
			title, strings.ToLower(title), m.SessionID); err != nil {
			return err
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO messages
			(session_id, turn, role, content, search, model, input_tokens, cached_tokens, output_tokens, created_at)
			VALUES (?,?,?,?,?,?,?,?,?,?)`,
		m.SessionID, m.Turn, m.Role, string(m.Content), strings.ToLower(strings.Join(texts, "\n")), m.Model,
		m.InputTokens, m.CachedTokens, m.OutputTokens, formatTime(m.CreatedAt))
	if err != nil {
		return err
	}
	m.ID, err = res.LastInsertId()
	if err != nil || len(m.Injected) == 0 {
		return err
	}
	data, err := json.Marshal(m.Injected)
	if err != nil {
		return fmt.Errorf("encode attached skills: %w", err)
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO message_skills(message_id,skills) VALUES(?,?)", m.ID, string(data))
	return err
}

// Messages возвращает сообщения диалога по порядку.
func (s *Store) Messages(ctx context.Context, sessionID string) ([]Message, error) {
	if err := exists(ctx, s.db, sessionExists, sessionID); err != nil {
		return nil, fmt.Errorf("read chat messages: %w", err)
	}
	return collect(ctx, s.db, "read chat messages", func(scan func(...any) error) (Message, error) {
		var m Message
		var content, created, injections string
		err := scan(&m.ID, &m.SessionID, &m.Turn, &m.Role, &content, &m.Model,
			&m.InputTokens, &m.CachedTokens, &m.OutputTokens, &created, &m.RevertedBy, &injections)
		if err != nil {
			return Message{}, err
		}
		if injections != "" {
			if err := json.Unmarshal([]byte(injections), &m.Injected); err != nil {
				return Message{}, fmt.Errorf("decode attached skills: %w", err)
			}
		}
		m.Content = json.RawMessage(content)
		m.CreatedAt, err = parseTime(created)
		return m, err
	}, `SELECT id, session_id, turn, role, content, model, input_tokens, cached_tokens, output_tokens, created_at, reverted_by,COALESCE(s.skills,'')
 FROM messages LEFT JOIN message_skills s ON s.message_id=messages.id WHERE session_id = ? ORDER BY id`, sessionID)
}

// AddPending записывает карточку, ждущую человека.
func (s *Store) AddPending(ctx context.Context, p Pending) (Pending, error) {
	switch p.Kind {
	case PendingQuestion, PendingCommand, PendingSwarm, PendingFetch:
	default:
		return Pending{}, fmt.Errorf("add pending card: unexpected kind %q", p.Kind)
	}
	if !json.Valid(p.Payload) {
		return Pending{}, errors.New("add pending card: payload is not valid JSON")
	}
	p.CreatedAt = s.stamp()
	err := s.tx(ctx, "add pending card", func(tx *sql.Tx) error {
		if err := exists(ctx, tx, turnExists, p.SessionID, p.Turn); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO pending
			(session_id, turn, kind, payload, open, answer, created_at, resolved_at) VALUES (?,?,?,?,1,'',?,'')`,
			p.SessionID, p.Turn, p.Kind, string(p.Payload), formatTime(p.CreatedAt))
		if err != nil {
			return err
		}
		p.ID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Pending{}, err
	}
	return p, nil
}

// OpenPending возвращает карточки диалога, ещё ждущие человека, по порядку.
func (s *Store) OpenPending(ctx context.Context, sessionID string) ([]Pending, error) {
	return collect(ctx, s.db, "read pending cards", func(scan func(...any) error) (Pending, error) {
		var p Pending
		var payload, created string
		err := scan(&p.ID, &p.SessionID, &p.Turn, &p.Kind, &payload, &created)
		if err != nil {
			return Pending{}, err
		}
		p.Payload = json.RawMessage(payload)
		p.CreatedAt, err = parseTime(created)
		return p, err
	}, `SELECT id, session_id, turn, kind, payload, created_at FROM pending
		WHERE session_id = ? AND open = 1 ORDER BY id`, sessionID)
}

// ResolvePending записывает ответ и закрывает карточку; уже закрытая — ErrNotFound.
func (s *Store) ResolvePending(ctx context.Context, id int64, answer json.RawMessage) error {
	if !json.Valid(answer) {
		return errors.New("resolve pending card: answer is not valid JSON")
	}
	res, err := s.db.ExecContext(ctx, "UPDATE pending SET open = 0, answer = ?, resolved_at = ? WHERE id = ? AND open = 1",
		string(answer), formatTime(s.stamp()), id)
	if err := affected(res, err, ErrNotFound); err != nil {
		return fmt.Errorf("resolve pending card %d: %w", id, err)
	}
	return nil
}

// AddCompaction записывает сжатие до сообщения UpTo включительно.
func (s *Store) AddCompaction(ctx context.Context, c Compaction) (Compaction, error) {
	if _, err := messageTexts(c.Content); err != nil {
		return Compaction{}, fmt.Errorf("add chat compaction: %w", err)
	}
	c.CreatedAt = s.stamp()
	err := s.tx(ctx, "add chat compaction", func(tx *sql.Tx) error {
		if err := exists(ctx, tx, "SELECT 1 FROM messages WHERE id = ? AND session_id = ?", c.UpTo, c.SessionID); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO compactions (session_id, up_to, content, created_at, model, paid, manual, input_tokens, output_tokens)
			VALUES (?,?,?,?,?,?,?,?,?)`, c.SessionID, c.UpTo, string(c.Content), formatTime(c.CreatedAt), c.Model, c.Paid, c.Manual, c.InputTokens, c.OutputTokens)
		if err != nil {
			return err
		}
		c.ID, err = res.LastInsertId()
		return err
	})
	if err != nil {
		return Compaction{}, err
	}
	return c, nil
}

func scanCompaction(scan func(...any) error) (Compaction, error) {
	var c Compaction
	var content, created string
	err := scan(&c.ID, &c.SessionID, &c.UpTo, &content, &created, &c.RevertedBy, &c.Model, &c.Paid, &c.Manual, &c.InputTokens, &c.OutputTokens)
	if err != nil {
		return Compaction{}, err
	}
	c.Content = json.RawMessage(content)
	c.CreatedAt, err = parseTime(created)
	return c, err
}

const selectCompactions = `SELECT id, session_id, up_to, content, created_at, reverted_by, model, paid, manual, input_tokens, output_tokens
	FROM compactions WHERE session_id = ? `

// LastCompaction возвращает последнее сжатие диалога; false — сжатий не было.
func (s *Store) LastCompaction(ctx context.Context, sessionID string) (Compaction, bool, error) {
	c, err := scanCompaction(s.db.QueryRowContext(ctx, selectCompactions+"ORDER BY id DESC LIMIT 1", sessionID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return Compaction{}, false, nil
	}
	if err != nil {
		return Compaction{}, false, fmt.Errorf("read chat compaction: %w", err)
	}
	return c, true, nil
}

// Compactions возвращает сжатия диалога по порядку.
func (s *Store) Compactions(ctx context.Context, sessionID string) ([]Compaction, error) {
	return collect(ctx, s.db, "read chat compactions", scanCompaction, selectCompactions+"ORDER BY id", sessionID)
}
