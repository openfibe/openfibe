// Package store — глобальный SQLite-журнал прогонов OpenFibe (дизайн §5.12):
// одна строка на прогон, ключ — run_id; сводка по ячейкам (class, workflow,
// local_model, executor). Пакет зависит только от стандартной библиотеки и драйвера
// modernc.org/sqlite и не импортирует другие пакеты ядра.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Classes — закрытый перечень классов задач (дизайн §5.12), в этом порядке.
var Classes = []string{"bugfix", "feature", "refactor", "test", "config_docs", "perf_sec"}

// ErrUnknownClass — класс задачи вне перечня Classes.
var ErrUnknownClass = errors.New("unknown task class")

// ValidateClass проверяет класс задачи: "" и значения из Classes допустимы.
func ValidateClass(c string) error {
	if c == "" {
		return nil
	}
	for _, known := range Classes {
		if c == known {
			return nil
		}
	}
	return fmt.Errorf("%w %q: allowed: %s", ErrUnknownClass, c, strings.Join(Classes, ", "))
}

// SchemaVersion — версия схемы, которую знает эта версия fibe.
const SchemaVersion = 2

// ErrSchemaTooNew — база создана более новой версией fibe.
var ErrSchemaTooNew = errors.New("journal was created by a newer version of fibe")

// DefaultMinN — порог достаточности данных ячейки по умолчанию (дизайн §5.12, §9.6).
const DefaultMinN = 10

// ResolveMinN выбирает порог достаточности: n, если он больше нуля; иначе DefaultMinN.
func ResolveMinN(n int) int {
	if n > 0 {
		return n
	}
	return DefaultMinN
}

// DefaultPath возвращает путь к файлу журнала: непустая FIBE_JOURNAL — она;
// иначе <home>/.local/share/fibe/journal.db.
func DefaultPath() (string, error) {
	if p := os.Getenv("FIBE_JOURNAL"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "fibe", "journal.db"), nil
}

// RepoKey возвращает ключ репозитория: абсолютный путь без символических ссылок.
func RepoKey(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("absolute path %q: %w", path, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("repository path %q: %w", abs, err)
	}
	return resolved, nil
}

// Entry — строка журнала, одна на прогон (ключ RunID).
type Entry struct {
	RunID              string    `json:"run_id"`
	TaskID             string    `json:"task_id"`
	Repo               string    `json:"repo"`
	Class              string    `json:"class"`
	EntryMode          string    `json:"entry_mode"`
	Slider             string    `json:"slider"`
	Workflow           string    `json:"workflow"`
	LocalModel         string    `json:"local_model"`
	Executor           string    `json:"executor"`
	Jobs               int       `json:"jobs"`
	GateMode           string    `json:"gate_mode"`
	CandidatesTotal    int       `json:"candidates_total"`
	CandidatesGreen    int       `json:"candidates_green"`
	UsedTestAuthor     bool      `json:"used_test_author"`
	ProbesTotal        int       `json:"probes_total"`
	ProbesPassed       int       `json:"probes_passed"`
	JudgeVerdict       string    `json:"judge_verdict"`
	JudgeRejectedGreen bool      `json:"judge_rejected_green"`
	UsedRepair         bool      `json:"used_repair"`
	UsedEscalate       bool      `json:"used_escalate"`
	FinalStatus        string    `json:"final_status"`
	LocalInTokens      int       `json:"local_in_tokens"`
	LocalOutTokens     int       `json:"local_out_tokens"`
	PaidCalls          int       `json:"paid_calls"`
	WallSec            float64   `json:"wall_sec"`
	StartedAt          time.Time `json:"started_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// Cell — ячейка статистики (class, workflow, local_model, executor).
type Cell struct {
	Class              string         `json:"class"`
	Workflow           string         `json:"workflow"`
	LocalModel         string         `json:"local_model"`
	Executor           string         `json:"executor"`
	N                  int            `json:"n"`
	Statuses           map[string]int `json:"statuses"`
	JudgeRejectedGreen int            `json:"judge_rejected_green"`
	Repairs            int            `json:"repairs"`
	Escalations        int            `json:"escalations"`
	AvgPaidCalls       float64        `json:"avg_paid_calls"`
	AvgWallSec         float64        `json:"avg_wall_sec"`
	Reliable           bool           `json:"reliable"`
}

// Journal — журнал прогонов по пути к файлу базы. Создание Journal не трогает диск:
// база открывается на каждый вызов и закрывается после него.
type Journal struct {
	path string
}

// New создаёт Journal для файла базы path (диск не трогается до первого вызова).
func New(path string) *Journal {
	return &Journal{path: path}
}

// Path возвращает путь к файлу базы журнала.
func (j *Journal) Path() string {
	return j.path
}

// schemaTooNewError — ошибка базы более новой версии с обоими номерами версий.
func schemaTooNewError(v int) error {
	return fmt.Errorf("%w: schema version %d, this version of fibe knows %d", ErrSchemaTooNew, v, SchemaVersion)
}

// queryer — источник QueryRowContext: и база, и транзакция.
type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// schemaVersion читает PRAGMA user_version — первый запрос к базе.
func schemaVersion(ctx context.Context, q queryer) (int, error) {
	var v int
	if err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return 0, fmt.Errorf("read journal schema version: %w", err)
	}
	return v, nil
}

// schema0DDL — схема версии 0 → 1: таблица прогонов и индекс по репозиторию.
const schema0DDL = `CREATE TABLE IF NOT EXISTS runs (
	run_id TEXT PRIMARY KEY,
	task_id TEXT NOT NULL,
	repo TEXT NOT NULL,
	class TEXT NOT NULL,
	entry_mode TEXT NOT NULL,
	slider TEXT NOT NULL,
	workflow TEXT NOT NULL,
	local_model TEXT NOT NULL,
	jobs INTEGER NOT NULL,
	gate_mode TEXT NOT NULL,
	candidates_total INTEGER NOT NULL,
	candidates_green INTEGER NOT NULL,
	used_test_author INTEGER NOT NULL,
	probes_total INTEGER NOT NULL,
	probes_passed INTEGER NOT NULL,
	judge_verdict TEXT NOT NULL,
	judge_rejected_green INTEGER NOT NULL,
	used_repair INTEGER NOT NULL,
	used_escalate INTEGER NOT NULL,
	final_status TEXT NOT NULL,
	local_in_tokens INTEGER NOT NULL,
	local_out_tokens INTEGER NOT NULL,
	paid_calls INTEGER NOT NULL,
	wall_sec REAL NOT NULL,
	started_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_runs_repo ON runs(repo);`

// executorDefault — исполнитель по умолчанию: колонка executor схемы v2
// объявлена с этим DEFAULT, им же пишется пустой Executor строки журнала.
const executorDefault = "cli"

// alterAddExecutor — шаг миграции v1 → v2: колонка исполнителя локальной полосы.
const alterAddExecutor = `ALTER TABLE runs ADD COLUMN executor TEXT NOT NULL DEFAULT 'cli'`

// migrate доводит базу до SchemaVersion в транзакции IMMEDIATE
// (_txlock=immediate в DSN); версия внутри транзакции перечитывается.
func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("journal migration transaction: %w", err)
	}
	v, err := schemaVersion(ctx, tx)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if v > SchemaVersion {
		_ = tx.Rollback()
		return schemaTooNewError(v)
	}
	if v < SchemaVersion {
		if v == 0 {
			if _, err := tx.Exec(schema0DDL); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("create journal schema: %w", err)
			}
		}
		// Шаг v1 → v2: колонка исполнителя (add-journal-executor, design §2).
		if _, err := tx.Exec(alterAddExecutor); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("journal migration v1 → v2: %w", err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("set journal schema version: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit journal migration: %w", err)
	}
	return nil
}

// upsertSQL — запись строки: при конфликте run_id обновляются все колонки,
// кроме run_id и started_at (started_at первой записи сохраняется).
const upsertSQL = `INSERT INTO runs (run_id, task_id, repo, class, entry_mode, slider, workflow, local_model, executor, jobs, gate_mode, candidates_total, candidates_green, used_test_author, probes_total, probes_passed, judge_verdict, judge_rejected_green, used_repair, used_escalate, final_status, local_in_tokens, local_out_tokens, paid_calls, wall_sec, started_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(run_id) DO UPDATE SET
	task_id=excluded.task_id, repo=excluded.repo, class=excluded.class,
	entry_mode=excluded.entry_mode, slider=excluded.slider, workflow=excluded.workflow,
	local_model=excluded.local_model, executor=excluded.executor, jobs=excluded.jobs, gate_mode=excluded.gate_mode,
	candidates_total=excluded.candidates_total, candidates_green=excluded.candidates_green,
	used_test_author=excluded.used_test_author, probes_total=excluded.probes_total,
	probes_passed=excluded.probes_passed, judge_verdict=excluded.judge_verdict,
	judge_rejected_green=excluded.judge_rejected_green, used_repair=excluded.used_repair,
	used_escalate=excluded.used_escalate, final_status=excluded.final_status,
	local_in_tokens=excluded.local_in_tokens, local_out_tokens=excluded.local_out_tokens,
	paid_calls=excluded.paid_calls, wall_sec=excluded.wall_sec, updated_at=excluded.updated_at`

// createMu упорядочивает создание файла журнала в процессе: закрытие любого
// дескриптора файла снимает POSIX-блокировки SQLite всего процесса, поэтому
// собственный дескриптор открывается только для ещё не существующего файла
// и закрывается до того, как другая горутина процесса откроет базу.
var createMu sync.Mutex

// ensureFile создаёт файл журнала с правами 0600, если его нет; существующий
// файл не открывается вовсе (D-021, правка по ревью 5c030da).
func ensureFile(path string) error {
	createMu.Lock()
	defer createMu.Unlock()
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check journal file: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil
		}
		return fmt.Errorf("create journal file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("create journal file: %w", err)
	}
	return nil
}

// dsn строит URI SQLite с экранированным путём: символы ?, # и % в пути
// не должны превращаться в параметры или фрагмент URI.
func dsn(path, params string) string {
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + params
}

// timeLayout — время строки журнала фиксированной ширины (UTC, наносекунды):
// строковое сравнение в ORDER BY совпадает с хронологическим.
const timeLayout = "2006-01-02T15:04:05.000000000Z07:00"

// openRW открывает базу на запись: каталог 0700, новый файл 0600
// (права существующих каталога и файла не меняются), один коннект,
// busy_timeout 5 с и транзакции IMMEDIATE.
func openRW(ctx context.Context, path string) (*sql.DB, error) {
	if path == "" {
		return nil, errors.New("journal path is not set")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create journal directory: %w", err)
	}
	if err := ensureFile(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(path, "_pragma=busy_timeout(5000)&_txlock=immediate"))
	if err != nil {
		return nil, fmt.Errorf("open journal database: %w", err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// b2i переводит булево поле строки журнала в INTEGER 0/1 для SQLite.
func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Upsert создаёт базу при необходимости и записывает строку e, заменяя строку
// с тем же RunID; StartedAt существующей строки сохраняется, UpdatedAt ставится
// временем записи (UTC). База более новой версии закрывается без единой записи.
func (j *Journal) Upsert(ctx context.Context, e Entry) error {
	db, err := openRW(ctx, j.path)
	if err != nil {
		return err
	}
	defer db.Close()
	// Первый запрос — версия схемы: более новая база не меняется побайтно.
	v, err := schemaVersion(ctx, db)
	if err != nil {
		return err
	}
	if v > SchemaVersion {
		return schemaTooNewError(v)
	}
	if err := migrate(ctx, db); err != nil {
		return err
	}
	executor := e.Executor
	if executor == "" {
		executor = executorDefault
	}
	_, err = db.ExecContext(ctx, upsertSQL,
		e.RunID, e.TaskID, e.Repo, e.Class, e.EntryMode, e.Slider, e.Workflow,
		e.LocalModel, executor, e.Jobs, e.GateMode, e.CandidatesTotal, e.CandidatesGreen,
		b2i(e.UsedTestAuthor), e.ProbesTotal, e.ProbesPassed, e.JudgeVerdict,
		b2i(e.JudgeRejectedGreen), b2i(e.UsedRepair), b2i(e.UsedEscalate),
		e.FinalStatus, e.LocalInTokens, e.LocalOutTokens, e.PaidCalls, e.WallSec,
		e.StartedAt.UTC().Format(timeLayout), time.Now().UTC().Format(timeLayout))
	if err != nil {
		return fmt.Errorf("write journal row %s: %w", e.RunID, err)
	}
	return nil
}

// openRO открывает базу на чтение (mode=ro) и проверяет версию схемы,
// возвращая её номер. Файла нет или версия 0 (пустой файл) — ok == false,
// база не создаётся.
func openRO(ctx context.Context, j *Journal) (*sql.DB, bool, int, error) {
	if _, err := os.Stat(j.path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, 0, nil
		}
		return nil, false, 0, fmt.Errorf("check journal file: %w", err)
	}
	db, err := sql.Open("sqlite", dsn(j.path, "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		return nil, false, 0, fmt.Errorf("open journal database: %w", err)
	}
	v, err := schemaVersion(ctx, db)
	if err != nil {
		_ = db.Close()
		return nil, false, 0, err
	}
	if v > SchemaVersion {
		_ = db.Close()
		return nil, false, 0, schemaTooNewError(v)
	}
	if v == 0 {
		// Пустой файл: строк нет, чтение ничего не меняет.
		_ = db.Close()
		return nil, false, 0, nil
	}
	return db, true, v, nil
}

// entryColumns — порядок колонок SELECT схемы v2, совпадающий с полями Entry.
const entryColumns = `run_id, task_id, repo, class, entry_mode, slider, workflow, local_model, executor, jobs, gate_mode, candidates_total, candidates_green, used_test_author, probes_total, probes_passed, judge_verdict, judge_rejected_green, used_repair, used_escalate, final_status, local_in_tokens, local_out_tokens, paid_calls, wall_sec, started_at, updated_at`

// entryColumnsV1 — те же колонки для базы версии 1: колонки executor нет,
// вместо неё подставляется 'cli' (исполнитель строк v1 — только CLI).
const entryColumnsV1 = `run_id, task_id, repo, class, entry_mode, slider, workflow, local_model, 'cli' AS executor, jobs, gate_mode, candidates_total, candidates_green, used_test_author, probes_total, probes_passed, judge_verdict, judge_rejected_green, used_repair, used_escalate, final_status, local_in_tokens, local_out_tokens, paid_calls, wall_sec, started_at, updated_at`

// scanEntry читает одну строку журнала из rows в Entry; время — текст RFC3339Nano в UTC.
func scanEntry(rows *sql.Rows) (Entry, error) {
	var (
		e                                 Entry
		usedTA, usedJRG, usedRep, usedEsc int
		startedAt, updatedAt              string
	)
	err := rows.Scan(
		&e.RunID, &e.TaskID, &e.Repo, &e.Class, &e.EntryMode, &e.Slider, &e.Workflow,
		&e.LocalModel, &e.Executor, &e.Jobs, &e.GateMode, &e.CandidatesTotal, &e.CandidatesGreen,
		&usedTA, &e.ProbesTotal, &e.ProbesPassed, &e.JudgeVerdict,
		&usedJRG, &usedRep, &usedEsc, &e.FinalStatus, &e.LocalInTokens, &e.LocalOutTokens,
		&e.PaidCalls, &e.WallSec, &startedAt, &updatedAt)
	if err != nil {
		return Entry{}, fmt.Errorf("read journal row: %w", err)
	}
	e.UsedTestAuthor = usedTA != 0
	e.JudgeRejectedGreen = usedJRG != 0
	e.UsedRepair = usedRep != 0
	e.UsedEscalate = usedEsc != 0
	started, err := time.Parse(time.RFC3339Nano, startedAt)
	if err != nil {
		return Entry{}, fmt.Errorf("parse journal started_at %q: %w", startedAt, err)
	}
	updated, err := time.Parse(time.RFC3339Nano, updatedAt)
	if err != nil {
		return Entry{}, fmt.Errorf("parse journal updated_at %q: %w", updatedAt, err)
	}
	e.StartedAt = started.UTC()
	e.UpdatedAt = updated.UTC()
	return e, nil
}

// Entries читает строки репозитория repo ("" — всех) в порядке started_at, run_id.
// Нет файла — (nil, nil) без создания файла. Для базы версии 1 колонка executor
// подставляется как 'cli' — файл при чтении не меняется (design §4).
func (j *Journal) Entries(ctx context.Context, repo string) ([]Entry, error) {
	db, ok, v, err := openRO(ctx, j)
	if err != nil || !ok {
		return nil, err
	}
	defer db.Close()
	cols := entryColumns
	if v == 1 {
		cols = entryColumnsV1
	}
	query := "SELECT " + cols + " FROM runs ORDER BY started_at, run_id"
	args := []any{}
	if repo != "" {
		query = "SELECT " + cols + " FROM runs WHERE repo = ? ORDER BY started_at, run_id"
		args = append(args, repo)
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query journal rows: %w", err)
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		e, sErr := scanEntry(rows)
		if sErr != nil {
			return nil, sErr
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read journal rows: %w", err)
	}
	return out, nil
}

// cellKey — ключ группировки сводки: (class, workflow, local_model, executor).
type cellKey struct{ class, workflow, model, executor string }

// Stats сводит строки репозитория repo ("" — всех) в ячейки; minN — порог
// Reliable (N >= minN). Нет файла или строк — (nil, nil) без создания файла.
// Сводка считается в Go по результату Entries: строк немного, а один код проще проверить.
func (j *Journal) Stats(ctx context.Context, repo string, minN int) ([]Cell, error) {
	es, err := j.Entries(ctx, repo)
	if err != nil || len(es) == 0 {
		return nil, err
	}
	order := make([]cellKey, 0, len(es))
	groups := make(map[cellKey][]Entry)
	for _, e := range es {
		k := cellKey{e.Class, e.Workflow, e.LocalModel, e.Executor}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], e)
	}
	cells := make([]Cell, 0, len(order))
	for _, k := range order {
		c := Cell{Class: k.class, Workflow: k.workflow, LocalModel: k.model, Executor: k.executor, Statuses: map[string]int{}}
		for _, e := range groups[k] {
			c.N++
			c.Statuses[e.FinalStatus]++
			if e.JudgeRejectedGreen {
				c.JudgeRejectedGreen++
			}
			if e.UsedRepair {
				c.Repairs++
			}
			if e.UsedEscalate {
				c.Escalations++
			}
			c.AvgPaidCalls += float64(e.PaidCalls)
			c.AvgWallSec += e.WallSec
		}
		c.AvgPaidCalls /= float64(c.N)
		c.AvgWallSec /= float64(c.N)
		c.Reliable = c.N >= minN
		cells = append(cells, c)
	}
	sort.Slice(cells, func(i, j int) bool {
		ri, rj := classRank(cells[i].Class), classRank(cells[j].Class)
		if ri != rj {
			return ri < rj
		}
		if cells[i].Class != cells[j].Class {
			return cells[i].Class < cells[j].Class
		}
		if cells[i].Workflow != cells[j].Workflow {
			return cells[i].Workflow < cells[j].Workflow
		}
		if cells[i].LocalModel != cells[j].LocalModel {
			return cells[i].LocalModel < cells[j].LocalModel
		}
		return cells[i].Executor < cells[j].Executor
	})
	return cells, nil
}

// classRank — порядок класса в сводке: позиция в Classes, пустой класс после них,
// неизвестные — после пустого (внутри группы — по имени).
func classRank(c string) int {
	if c == "" {
		return len(Classes)
	}
	for i, known := range Classes {
		if c == known {
			return i
		}
	}
	return len(Classes) + 1
}

// ReportColumns — заголовки таблицы сводки fibe report; окно показывает ту же таблицу.
var ReportColumns = []string{"class", "workflow", "model", "executor", "N", "ready", "unjudged", "NEEDS_HUMAN", "awaits select", "interrupted", "rejected", "repair", "escalation", "avg paid", "avg time", "data"}

// ReportRow — ячейка строкой таблицы fibe report: числа отформатированы здесь,
// чтобы CLI и окно показывали их одинаково (округление Go, а не браузера).
func ReportRow(c Cell) []string {
	class := c.Class
	if class == "" {
		class = "class not set"
	}
	model := c.LocalModel
	if model == "" {
		model = "—"
	}
	data := ""
	if !c.Reliable {
		data = "not enough data"
	}
	return []string{
		class, c.Workflow, model, c.Executor, strconv.Itoa(c.N),
		strconv.Itoa(c.Statuses["READY_FOR_REVIEW"]), strconv.Itoa(c.Statuses["READY_FOR_REVIEW_UNJUDGED"]),
		strconv.Itoa(c.Statuses["NEEDS_HUMAN"]), strconv.Itoa(c.Statuses["JUDGE_UNAVAILABLE"]), strconv.Itoa(c.Statuses["INTERRUPTED"]),
		share(c.JudgeRejectedGreen, c.N), share(c.Repairs, c.N), share(c.Escalations, c.N),
		fmt.Sprintf("%.1f", c.AvgPaidCalls), fmt.Sprintf("%.1f s", c.AvgWallSec), data,
	}
}

// share — счётчик с долей в процентах, округлённой до целого ("k (p%)").
func share(k, n int) string {
	return fmt.Sprintf("%d (%.0f%%)", k, 100*float64(k)/float64(n))
}
