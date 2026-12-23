package history_test

import (
	"database/sql"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"path/filepath"
	"testing"
)

func TestSpecReviewPendingDispatchRecovery(t *testing.T) {
	ctx := t.Context()
	s := hstOpen(t, filepath.Join(t.TempDir(), "chat.db"))
	id := hstSession(t, s, history.Session{}).ID
	_, err := s.UpdateSpec(ctx, id, "demo", 0, func(v *history.SpecReview) error {
		v.Interrupt("select", history.PendingSpecPreview)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := s.CurrentSpec(ctx, id); err != nil || v.State != "stale" || v.Spent != 0 {
		t.Fatal(v, err)
	}
}

func TestSpecReviewReservation(t *testing.T) {
	for _, started := range []bool{false, true} {
		ctx := t.Context()
		path := filepath.Join(t.TempDir(), "chat.db")
		s := hstOpen(t, path)
		id := hstSession(t, s, history.Session{}).ID
		r, err := s.UpdateSpec(ctx, id, "change", 0, func(r *history.SpecReview) error {
			r.State = "consent"
			r.Limit = 2
			r.Attempts = []history.SpecAttempt{{Generation: 42, Snapshot: "abc", Authors: []string{"author"}, Calls: []history.SpecCall{{Profile: "a"}, {Profile: "b"}}}}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		ch := make(chan error, 2)
		for range 2 {
			go func() {
				_, err := s.UpdateSpec(ctx, id, r.Change, r.Revision, func(v *history.SpecReview) error { return v.ReservePair("abc") })
				ch <- err
			}()
		}
		if (<-ch == nil) == (<-ch == nil) {
			t.Fatal("expected one reservation")
		}
		v, err := s.CurrentSpec(ctx, id)
		if err != nil || v.Reserved != 2 {
			t.Fatal(v, err)
		}
		if started {
			v, err = s.UpdateSpec(ctx, id, v.Change, v.Revision, func(v *history.SpecReview) error { return v.StartCall("abc", 0) })
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.UpdateSpec(ctx, id, v.Change, v.Revision, func(v *history.SpecReview) error { return v.StartCall("abc", 0) }); err == nil {
				t.Fatal("charged twice")
			}
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
		s = hstOpen(t, path)
		for range 2 {
			if _, err = s.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			v, err = s.CurrentSpec(ctx, id)
			if err != nil || v.State != "stale" || v.Reserved != 0 || v.Latest().Generation != 42 || v.Latest().Calls[1].State != "cancelled" {
				t.Fatal(v, err)
			}
			if started && (v.Spent != 1 || v.Latest().Calls[0].State != "unknown") {
				t.Fatal(v)
			}
			if !started && v.Spent != 0 {
				t.Fatal(v)
			}
		}
		fork, err := s.ForkSession(ctx, id, 1, history.Session{Repo: "/repo"})
		if err != nil {
			t.Fatal(err)
		}
		other := fork.ID
		if got, err := s.CurrentSpec(ctx, other); err != nil || got.Revision != 0 {
			t.Fatal(got, err)
		}
		_, err = s.UpdateSpec(ctx, id, "change", v.Revision, func(v *history.SpecReview) error {
			v.State = "consent"
			v.Attempts = append(v.Attempts, history.SpecAttempt{Snapshot: "def", Calls: []history.SpecCall{{Profile: "new"}, {Profile: "b"}}})
			return v.ReservePair("def")
		})
		if (err != nil) != started {
			t.Fatal(err)
		}
	}
}

func TestSpecReviewMigrationAndCancel(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "history.db")
	s := hstOpen(t, file)
	id := hstSession(t, s, history.Session{}).ID
	if err := s.SaveFollow(ctx, id, history.Follow{State: "active", Change: "A"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DROP TABLE spec_reviews; PRAGMA user_version=20"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, file)
	if _, err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if f, e := s.Follow(ctx, id); e != nil || f.State != "paused" || f.Change != "A" {
		t.Fatal(f, e)
	}
	if err = s.RecordPlanAuthor(ctx, id, "A", "writer"); err != nil {
		t.Fatal(err)
	}
	if v, e := s.CurrentSpec(ctx, id); e != nil || v.State != "" || v.Change != "" {
		t.Fatal(v, e)
	}
	v, err := s.UpdateSpec(ctx, id, "A", 0, func(r *history.SpecReview) error {
		r.State = "consent"
		r.Limit = 4
		r.Attempts = []history.SpecAttempt{{Snapshot: "1", Calls: []history.SpecCall{{}, {}}}}
		return r.ReservePair("1")
	})
	if err != nil || len(v.Authors) != 1 {
		t.Fatal(err, v)
	}
	cancelled, err := s.UpdateSpec(ctx, id, "A", v.Revision, func(v *history.SpecReview) error { v.Interrupt("cancelled", "stop"); return nil })
	if err != nil || cancelled.Reserved != 0 {
		t.Fatal(cancelled, err)
	}
	if _, err = s.UpdateSpec(ctx, id, "A", v.Revision, func(v *history.SpecReview) error { return v.StartCall("1", 0) }); err == nil {
		t.Fatal("stale call accepted")
	}
}
