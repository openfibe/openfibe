package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const PendingSpecPreview = "prepare automatic review after this turn"

// SpecReview хранит решения без содержимого отправленных файлов.
// Наибольшая ревизия диалога указывает на последний выбор, включая отмену.
type SpecReview struct {
	TargetRun                      int64
	Session, Change, State, Reason string
	Revision                       int64
	Spent, Reserved, Limit         int
	Authors                        []string
	Branch, Method                 string
	Extra                          []string
	Pending                        *Follow
	Attempts                       []SpecAttempt
	Objections                     []SpecCall
	RejectedPlan                   string
	RejectedFiles                  map[string]string
}

type SpecAttempt struct {
	Runs                                                                             []int64
	Selected                                                                         int64
	Branch                                                                           string
	Generation                                                                       int64
	Snapshot, Head, BranchSHA, Plan, Requirements, Inputs, Method, Recipients, Patch string
	Authors                                                                          []string
	Files                                                                            []string
	Bytes                                                                            int
	Calls                                                                            []SpecCall
}
type SpecCall struct {
	Profile, Model, Family, Provider, Address string
	State, Reason, Verdict                    string
	Findings                                  json.RawMessage
	InputTokens, OutputTokens                 int
}

func (r *SpecReview) Latest() *SpecAttempt {
	if len(r.Attempts) == 0 {
		return nil
	}
	return &r.Attempts[len(r.Attempts)-1]
}

func loadSpec(ctx context.Context, q queryer, id, name string, current bool) (SpecReview, error) {
	var data string
	err := q.QueryRowContext(ctx, "SELECT data FROM spec_reviews WHERE session_id=? AND ((? AND revision>0) OR (NOT ? AND change_name=?)) ORDER BY revision DESC LIMIT 1", id, current, current, name).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return SpecReview{Session: id, Change: name}, nil
	}
	if err != nil {
		return SpecReview{}, fmt.Errorf("load spec review: %w", err)
	}
	var r SpecReview
	if err = json.Unmarshal([]byte(data), &r); err != nil {
		return r, fmt.Errorf("decode spec review: %w", err)
	}
	return r, nil
}

func (s *Store) CurrentSpec(ctx context.Context, id string) (SpecReview, error) {
	return loadSpec(ctx, s.db, id, "", true)
}

func saveSpec(ctx context.Context, tx *sql.Tx, r SpecReview) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO spec_reviews(session_id,change_name,revision,data) VALUES(?,?,?,?) ON CONFLICT(session_id,change_name) DO UPDATE SET revision=excluded.revision,data=excluded.data", r.Session, r.Change, r.Revision, string(b))
	return err
}

// UpdateSpec сверяет версию диалога в той же транзакции, что и резерв или отправка.
func (s *Store) UpdateSpec(ctx context.Context, id, name string, revision int64, update func(*SpecReview) error) (r SpecReview, err error) {
	err = s.tx(ctx, "update spec review", func(tx *sql.Tx) error {
		current, e := loadSpec(ctx, tx, id, "", true)
		if e != nil {
			return e
		}
		if current.Revision != revision {
			return errors.New("spec review changed, refresh before continuing")
		}
		r = current
		if current.Change != name {
			if current.State == "checking" {
				return errors.New("cancel the current review first")
			}
			r, e = loadSpec(ctx, tx, id, name, false)
			if e != nil {
				return e
			}
			if r.Revision < 1 {
				r.Session = id
				r.Change = name
			}
			r.State = "select"
			r.Pending = nil
		}
		r.Revision = revision + 1
		if e = update(&r); e != nil {
			return e
		}
		return saveSpec(ctx, tx, r)
	})
	return
}

func (r *SpecReview) ReservePair(snapshot string) error {
	a := r.Latest()
	if r.State != "consent" || a == nil || snapshot == "" || a.Snapshot != snapshot || len(a.Calls) != 2 || r.Reserved != 0 {
		return errors.New("confirm this spec review before sending")
	}
	if r.Limit-r.Spent < 2 {
		return errors.New("increase the spec review limit to cover both calls")
	}
	for i := range a.Calls {
		a.Calls[i].State = "reserved"
	}
	r.Reserved = 2
	r.State = "checking"
	return nil
}

func (r *SpecReview) StartCall(snapshot string, pos int) error {
	a := r.Latest()
	if r.State != "checking" || a == nil || a.Snapshot != snapshot || pos < 0 || pos >= len(a.Calls) || a.Calls[pos].State != "reserved" || r.Reserved < 1 {
		return errors.New("spec review call is no longer reserved")
	}
	r.Reserved--
	r.Spent++
	a.Calls[pos].State = "started"
	return nil
}

func (r *SpecReview) Interrupt(state, reason string) {
	if a := r.Latest(); a != nil {
		for i, c := range a.Calls {
			switch c.State {
			case "reserved":
				a.Calls[i].State = "cancelled"
			case "started":
				a.Calls[i].State = "unknown"
			}
		}
	}
	r.Reserved = 0
	r.State, r.Reason = state, reason
}

func recoverSpecReviews(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT data FROM spec_reviews WHERE json_extract(data,'$.State') IN ('checking','approved','consent') OR (json_extract(data,'$.State')='select' AND json_extract(data,'$.Reason')=?)", PendingSpecPreview)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []SpecReview
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		var r SpecReview
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return err
		}
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range list {
		r.Interrupt("stale", "application restarted, review the current inputs again")
		if err := saveSpec(ctx, tx, r); err != nil {
			return err
		}
	}
	return nil
}

// SpecHistory включает отменённые попытки и изменения, с которых переключились.
func (s *Store) SpecHistory(ctx context.Context, id string) ([]SpecReview, error) {
	return collect(ctx, s.db, "read spec history", func(scan func(...any) error) (SpecReview, error) {
		var r SpecReview
		var raw string
		if err := scan(&raw); err != nil {
			return r, err
		}
		err := json.Unmarshal([]byte(raw), &r)
		return r, err
	}, "SELECT data FROM spec_reviews WHERE session_id=? ORDER BY revision", id)
}

func (s *Store) RecordPlanAuthor(ctx context.Context, id, name, family string) error {
	return s.tx(ctx, "record plan author", func(tx *sql.Tx) error {
		r, err := loadSpec(ctx, tx, id, name, false)
		if err != nil {
			return err
		}
		for _, f := range r.Authors {
			if f == family {
				return nil
			}
		}
		r.Authors = append(r.Authors, family)
		return saveSpec(ctx, tx, r)
	})
}

func bindSpecRun(ctx context.Context, tx *sql.Tx, run Run) error {
	v, err := loadSpec(ctx, tx, run.SessionID, "", true)
	if err != nil || v.State == "" || v.State == "cancelled" {
		return err
	}
	if v.Latest() == nil || v.State != "approved" && v.State != "active" {
		return errors.New("review the spec before queuing a run")
	}
	v.Latest().Runs = append(v.Latest().Runs, run.ID)
	v.Revision++
	return saveSpec(ctx, tx, v)
}

// StartReviewedFollow сохраняет начало ведения и расходует допуск одной транзакцией.
func (s *Store) StartReviewedFollow(ctx context.Context, id string, revision int64, f Follow) error {
	return s.tx(ctx, "start reviewed carry request", func(tx *sql.Tx) error {
		v, e := loadSpec(ctx, tx, id, "", true)
		if e != nil {
			return e
		}
		if v.Revision != revision || v.Change != f.Change || v.State != "approved" || v.Method != "follow" || v.Pending == nil {
			return errors.New("carry approval changed")
		}
		v.State, v.Reason = "active", "implementation started"
		v.Revision++
		v.Pending = nil
		v.Objections = nil
		if e = saveSpec(ctx, tx, v); e != nil {
			return e
		}
		return saveFollow(ctx, tx, id, f)
	})
}
