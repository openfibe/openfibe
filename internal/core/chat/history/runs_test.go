package history_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// add-gui 3.2: прогоны роя диалога (design §8.1).

func TestRuns(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	x := hstSession(t, s, history.Session{})
	r1, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Card: 7, Task: "почини", Reason: "долго", Slider: "balanced", Base: "abc", Dirty: []string{"a.go", "b.go"}, State: history.RunQueued})
	if err != nil {
		t.Fatal(err)
	}
	if r1.ID == 0 || r1.State != history.RunProposed || r1.CreatedAt.IsZero() {
		t.Fatalf("запись: %+v", r1)
	}
	r2, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Task: "второй", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.RunByID(ctx, r1.ID); err != nil || got.SessionID != x.ID {
		t.Fatal(got, err)
	}
	got, err := s.GetRun(ctx, x.ID, r1.ID)
	if err != nil || got.Card != 7 || got.Task != "почини" || got.Reason != "долго" || got.Base != "abc" || !slices.Equal(got.Dirty, []string{"a.go", "b.go"}) {
		t.Fatalf("чтение: %+v %v", got, err)
	}
	g2, _ := s.GetRun(ctx, x.ID, r2.ID)
	if g2.Dirty == nil || len(g2.Dirty) != 0 {
		t.Errorf("пустой список файлов: %#v", g2.Dirty)
	}
	// Прогон пишется раньше своей карточки: первая карточка записывается.
	g2.Card = 5
	if err := s.UpdateRun(ctx, g2); err != nil {
		t.Fatal(err)
	}
	if back, _ := s.GetRun(ctx, x.ID, r2.ID); back.Card != 5 {
		t.Errorf("карточка прогона без карточки: %d", back.Card)
	}

	before, _ := s.Session(ctx, x.ID)
	at := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	got.Task, got.Slider, got.Base, got.Dirty = "иначе", "quality", "def", nil
	got.State, got.QueuedAt, got.StartedAt, got.EndedAt = history.RunFinished, at, at.Add(time.Minute), at.Add(time.Hour)
	got.TaskID, got.Status, got.RunDir, got.Error, got.PaidCalls, got.Noted = "c-1", "READY_FOR_REVIEW", "/r/.fibe/runs/c-1", "e", 3, true
	got.Reason, got.Card = "чужое", 99 // не меняются
	if err := s.UpdateRun(ctx, got); err != nil {
		t.Fatal(err)
	}
	back, _ := s.GetRun(ctx, x.ID, r1.ID)
	want := got
	want.Reason, want.Card, want.Dirty = "долго", 7, []string{}
	if !runEqual(back, want) {
		t.Fatalf("после записи:\n%+v\n%+v", back, want)
	}
	if after, _ := s.Session(ctx, x.ID); !after.UpdatedAt.After(before.UpdatedAt) {
		t.Error("прогон не продлил диалог")
	}
	all, err := s.Runs(ctx, x.ID)
	if err != nil || len(all) != 2 || all[0].ID != r1.ID || all[1].ID != r2.ID {
		t.Fatalf("список: %+v %v", all, err)
	}

	other := hstSession(t, s, history.Session{})
	if _, err := s.GetRun(ctx, other.ID, r1.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("чужой прогон: %v", err)
	}
	moved := got
	moved.SessionID = other.ID
	if err := s.UpdateRun(ctx, moved); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("запись чужого: %v", err)
	}
	bad := got
	bad.State = "done"
	if err := s.UpdateRun(ctx, bad); err == nil {
		t.Error("неизвестное состояние записано")
	}
	if _, err := s.AddRun(ctx, history.Run{SessionID: "нет"}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("неизвестный диалог: %v", err)
	}
	if err := s.DeleteSession(ctx, x.ID); err != nil {
		t.Fatal(err)
	}
	if left, err := s.Runs(ctx, x.ID); err != nil || len(left) != 0 {
		t.Errorf("после удаления: %+v %v", left, err)
	}
}

func runEqual(a, b history.Run) bool {
	return a.ID == b.ID && a.SessionID == b.SessionID && a.Card == b.Card && a.FromModel == b.FromModel && a.Task == b.Task && a.Reason == b.Reason &&
		a.Slider == b.Slider && a.Base == b.Base && slices.Equal(a.Dirty, b.Dirty) && a.State == b.State && a.TaskID == b.TaskID &&
		a.Status == b.Status && a.RunDir == b.RunDir && a.Error == b.Error && a.PaidCalls == b.PaidCalls && a.Noted == b.Noted &&
		a.CreatedAt.Equal(b.CreatedAt) && a.QueuedAt.Equal(b.QueuedAt) && a.StartedAt.Equal(b.StartedAt) && a.EndedAt.Equal(b.EndedAt)
}

// Автозапуск сразу виден очереди. Изменить источник при обновлении нельзя.
func TestAddQueuedRun(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	x := hstSession(t, s, history.Session{})
	r, err := s.AddQueuedRun(ctx, history.Run{SessionID: x.ID, FromModel: true, Task: "задача"})
	if err != nil || r.State != history.RunQueued || r.CreatedAt.IsZero() || !r.QueuedAt.Equal(r.CreatedAt) {
		t.Fatalf("запись в очередь: %+v %v", r, err)
	}
	queued, err := s.QueuedRuns(ctx)
	if err != nil || len(queued) != 1 || !runEqual(queued[0], r) || !queued[0].FromModel {
		t.Fatalf("очередь: %+v %v", queued, err)
	}
	r.FromModel = false
	if err := s.UpdateRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetRun(ctx, x.ID, r.ID); err != nil || !got.FromModel {
		t.Fatalf("источник после обновления: %+v %v", got, err)
	}
}

// Очередь приложения — по времени подтверждения, из всех диалогов.
func TestQueuedRuns(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a, b := hstSession(t, s, history.Session{}), hstSession(t, s, history.Session{})
	at := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	queue := func(sid string, q time.Time, st history.RunState) history.Run {
		r, err := s.AddRun(ctx, history.Run{SessionID: sid, Task: "t", Slider: "cheap"})
		if err != nil {
			t.Fatal(err)
		}
		r.State, r.QueuedAt = st, q
		if err := s.UpdateRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	late := queue(a.ID, at.Add(time.Minute), history.RunQueued)
	early := queue(b.ID, at, history.RunQueued)
	queue(a.ID, at.Add(-time.Minute), history.RunRunning)
	got, err := s.QueuedRuns(ctx)
	if err != nil || len(got) != 2 || got[0].ID != early.ID || got[1].ID != late.ID {
		t.Fatalf("очередь: %+v %v", got, err)
	}
}

// После перезапуска ни один прогон не идёт сам: подтверждённый ждёт
// подтверждения заново, идущий — прерван; прочие не меняются.
func TestRecoverRuns(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{})
	ids := map[history.RunState]int64{}
	for _, st := range []history.RunState{history.RunProposed, history.RunQueued, history.RunRunning, history.RunFinished, history.RunRejected} {
		r, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Task: string(st), Slider: "cheap"})
		if err != nil {
			t.Fatal(err)
		}
		r.State = st
		if st == history.RunQueued || st == history.RunRunning {
			r.QueuedAt = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
		}
		if err := s.UpdateRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		ids[st] = r.ID
	}
	_ = s.Close()
	s = hstOpen(t, path)
	if _, err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	for st, want := range map[history.RunState]history.RunState{
		history.RunProposed: history.RunProposed, history.RunQueued: history.RunProposed, history.RunRunning: history.RunInterrupted,
		history.RunFinished: history.RunFinished, history.RunRejected: history.RunRejected,
	} {
		r, err := s.GetRun(ctx, x.ID, ids[st])
		if err != nil || r.State != want {
			t.Errorf("%s: %+v %v", st, r, err)
		}
		if st == history.RunQueued && !r.QueuedAt.IsZero() {
			t.Errorf("очередь не сброшена: %+v", r)
		}
		if st == history.RunRunning && r.EndedAt.IsZero() {
			t.Errorf("прерванный без времени: %+v", r)
		}
	}
	if q, _ := s.QueuedRuns(ctx); len(q) != 0 {
		t.Errorf("очередь после запуска: %+v", q)
	}
}

// swarm-unknown-toolchain 3.1: набор и итог пробы — часть записи прогона; пустое — нет.
func TestRunToolchainAndTrialRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	x := hstSession(t, s, history.Session{})
	r, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Task: "t", Slider: "cheap", Toolchain: json.RawMessage(`{"check":"make check"}`)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRun(ctx, x.ID, r.ID)
	if err != nil || string(got.Toolchain) != `{"check":"make check"}` || len(got.Trial) != 0 {
		t.Fatalf("после записи: %+v %v", got, err)
	}
	got.Trial = json.RawMessage(`{"step":"check","exit_code":1}`)
	if err := s.UpdateRun(ctx, got); err != nil {
		t.Fatal(err)
	}
	back, _ := s.GetRun(ctx, x.ID, r.ID)
	if string(back.Toolchain) != `{"check":"make check"}` || string(back.Trial) != `{"step":"check","exit_code":1}` {
		t.Fatalf("после правки: %+v", back)
	}
	back.Toolchain, back.Trial = nil, nil
	if err := s.UpdateRun(ctx, back); err != nil {
		t.Fatal(err)
	}
	if end, _ := s.GetRun(ctx, x.ID, r.ID); len(end.Toolchain) != 0 || len(end.Trial) != 0 {
		t.Fatalf("после стирания: %+v", end)
	}
}

// Состояние trying — допустимое; при запуске приложения оно, как queued, снова proposed.
func TestRecoverTryingRun(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{})
	r, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Task: "t", Slider: "cheap", Toolchain: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	r.State, r.QueuedAt = history.RunTrying, time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	if err := s.UpdateRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s = hstOpen(t, path)
	if _, err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRun(ctx, x.ID, r.ID)
	if err != nil || got.State != history.RunProposed || !got.QueuedAt.IsZero() {
		t.Fatalf("после запуска: %+v %v", got, err)
	}
}

// Миграция 8 → 9: база прежней версии открывается, старые прогоны читаются без набора.
func TestRunsMigrateFromV8(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{Title: "old"})
	r, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Task: "старый", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("ALTER TABLE runs DROP COLUMN toolchain; ALTER TABLE runs DROP COLUMN trial; ALTER TABLE runs DROP COLUMN usage; ALTER TABLE runs DROP COLUMN from_model; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 8"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	got, err := s.GetRun(ctx, x.ID, r.ID)
	if err != nil || got.Task != "старый" || len(got.Toolchain) != 0 || len(got.Trial) != 0 {
		t.Fatalf("после миграции: %+v %v", got, err)
	}
	if got.Usage != nil {
		t.Errorf("прогон прежней версии со счётом: %+v", got.Usage)
	}
	if history.SchemaVersion != 21 {
		t.Fatalf("SchemaVersion = %d", history.SchemaVersion)
	}
}

// Миграция 9 → 10 (gui-agents-panel-history, design §3): база прежней версии
// открывается, прогон сохраняется прогоном без счёта.
func TestRunsMigrateFromV9(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{Title: "old"})
	r, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Task: "старый", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("ALTER TABLE runs DROP COLUMN usage; ALTER TABLE runs DROP COLUMN from_model; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 9"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	got, err := s.GetRun(ctx, x.ID, r.ID)
	if err != nil || got.Task != "старый" || got.Usage != nil {
		t.Fatalf("после миграции: %+v %v", got, err)
	}
	if history.SchemaVersion != 21 {
		t.Fatalf("SchemaVersion = %d", history.SchemaVersion)
	}
}

// Миграция 10 → 11: кнопка, карточка и автозапуск прежней сборки.
func TestRunsMigrateFromV10(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{})
	for _, card := range []int64{0, 7, -1} {
		if _, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Card: card, Task: "задача"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("ALTER TABLE runs DROP COLUMN from_model; ALTER TABLE runs DROP COLUMN reserve_model; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 10"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	runs, err := s.Runs(ctx, x.ID)
	if err != nil || len(runs) != 3 || runs[0].FromModel || runs[0].Card != 0 ||
		!runs[1].FromModel || runs[1].Card != 7 || !runs[2].FromModel || runs[2].Card != 0 {
		t.Fatalf("после миграции: %+v %v", runs, err)
	}
}

// Счёт прогона переживает закрытие и открытие хранилища («Счёт переживает
// перезапуск»): полный и нулевой счёт читаются теми же числами.
func TestRunUsageSurvivesReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	x := hstSession(t, s, history.Session{})
	r, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Task: "t", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	want := &history.RunUsage{Paid: history.Spend{Calls: 5, InputTokens: 1000, OutputTokens: 100},
		Free: history.Spend{Calls: 4, InputTokens: 300, OutputTokens: 30}}
	r.Usage = want
	if err := s.UpdateRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	got, err := s.GetRun(ctx, x.ID, r.ID)
	if err != nil || got.Usage == nil || *got.Usage != *want {
		t.Fatalf("после перезапуска: %+v %v", got, err)
	}
}

// Отсутствие счёта отличается от нулевого: прогон без записи счёта — Usage nil,
// прогон с записанным нулевым счётом — ненулевой указатель на нулевой счёт.
func TestRunUsageNilDiffersFromZero(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	x := hstSession(t, s, history.Session{})
	r, err := s.AddRun(ctx, history.Run{SessionID: x.ID, Task: "t", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetRun(ctx, x.ID, r.ID); err != nil || got.Usage != nil {
		t.Fatalf("прогон без записи счёта: %+v %v", got, err)
	}
	r.Usage = &history.RunUsage{}
	if err := s.UpdateRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRun(ctx, x.ID, r.ID)
	if err != nil || got.Usage == nil || *got.Usage != (history.RunUsage{}) {
		t.Fatalf("нулевой счёт: %+v %v", got, err)
	}
}
