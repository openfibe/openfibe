package history_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func hstAction(t *testing.T, s *history.Store, a history.Action) history.Action {
	t.Helper()
	out, err := s.AddAction(context.Background(), a)
	if err != nil {
		t.Fatalf("AddAction: %v", err)
	}
	return out
}

func TestActions(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	id := hstSession(t, s, history.Session{}).ID
	turn := hstTurn(t, s, id)
	m1 := hstSay(t, s, id, turn, "user", `"раз"`)
	a1 := hstAction(t, s, history.Action{SessionID: id, Turn: turn, Message: m1.ID, Tool: "write_file", Before: "t0", After: "t1", Head: "h"})
	m2 := hstSay(t, s, id, turn, "assistant", `"два"`)
	a2 := hstAction(t, s, history.Action{SessionID: id, Turn: turn, Message: m2.ID, Tool: "terminal", Before: "t1", After: ""})
	a3 := hstAction(t, s, history.Action{SessionID: id, Message: m2.ID, Tool: "revert", Before: "t2", After: "t3"})
	if a1.ID == 0 || a1.CreatedAt.IsZero() || a2.ID <= a1.ID {
		t.Errorf("записи: %+v %+v", a1, a2)
	}
	all, err := s.Actions(ctx, id, m1.ID)
	if err != nil || !slices.Equal(all, []history.Action{a1, a2, a3}) {
		t.Errorf("все: %+v, %v", all, err)
	}
	later, err := s.Actions(ctx, id, m2.ID)
	if err != nil || !slices.Equal(later, []history.Action{a2, a3}) {
		t.Errorf("после второго: %+v, %v", later, err)
	}
	other := hstSession(t, s, history.Session{}).ID
	if got, err := s.Actions(ctx, other, 0); err != nil || len(got) != 0 {
		t.Errorf("чужой диалог: %+v, %v", got, err)
	}
	if _, err := s.AddAction(ctx, history.Action{SessionID: "нет", Tool: "x"}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("неизвестный диалог: %v", err)
	}
	if _, err := s.AddAction(ctx, history.Action{SessionID: id}); err == nil {
		t.Error("действие без инструмента записано")
	}
	if err := s.DeleteSession(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Actions(ctx, id, 0); err != nil || len(got) != 0 {
		t.Errorf("после удаления: %+v, %v", got, err)
	}
}

func hstReverted(t *testing.T, s *history.Store, id string) []int64 {
	t.Helper()
	msgs, err := s.Messages(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]int64, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.RevertedBy)
	}
	return out
}

func TestRevertLifecycle(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	id := hstSession(t, s, history.Session{}).ID
	t1 := hstTurn(t, s, id)
	hstSay(t, s, id, t1, "user", `"первое"`)
	hstFinish(t, s, id, t1, history.TurnDone)
	t2 := hstTurn(t, s, id)
	m2 := hstSay(t, s, id, t2, "user", `"второе"`)
	hstSay(t, s, id, t2, "assistant", `"ответ"`)
	hstFinish(t, s, id, t2, history.TurnDone)

	if _, ok, err := s.LastRevert(ctx, id); ok || err != nil {
		t.Errorf("откатов ещё нет: %v %v", ok, err)
	}
	paths := []history.RevertPath{{Path: "a.go", Mode: "100644", Blob: "b1"}, {Path: "gen.go"}}
	r, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m2.ID, Kind: history.RevertAll, Before: "pre", Paths: paths})
	if err != nil || r.ID == 0 || r.State != history.RevertApplying || r.CreatedAt.IsZero() {
		t.Fatalf("AddRevert: %+v, %v", r, err)
	}
	if got := hstReverted(t, s, id); !slices.Equal(got, []int64{0, r.ID, r.ID}) {
		t.Errorf("пометки: %v", got)
	}
	if err := s.FinishRevert(ctx, r.ID, "post"); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRevert(ctx, r.ID, "post"); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("второй FinishRevert: %v", err)
	}
	last, ok, err := s.LastRevert(ctx, id)
	if err != nil || !ok || last.State != history.RevertDone || last.After != "post" || last.Before != "pre" || !slices.Equal(last.Paths, paths) || last.Kind != history.RevertAll {
		t.Errorf("последний: %+v, %v", last, err)
	}
	if err := s.UndoRevert(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if got := hstReverted(t, s, id); !slices.Equal(got, []int64{0, 0, 0}) {
		t.Errorf("после отмены: %v", got)
	}
	if err := s.UndoRevert(ctx, r.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("вторая отмена: %v", err)
	}

	// Откат только файлов сообщения не трогает; запечатанный не отменяется.
	f, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m2.ID, Kind: history.RevertFiles})
	if err != nil {
		t.Fatal(err)
	}
	if got := hstReverted(t, s, id); !slices.Equal(got, []int64{0, 0, 0}) {
		t.Errorf("откат файлов пометил сообщения: %v", got)
	}
	if err := s.FinishRevert(ctx, f.ID, "post2"); err != nil {
		t.Fatal(err)
	}
	if err := s.SealReverts(ctx, id); err != nil {
		t.Fatal(err)
	}
	if last, _, _ := s.LastRevert(ctx, id); last.ID != f.ID || last.State != history.RevertSealed {
		t.Errorf("запечатан: %+v", last)
	}
	if err := s.UndoRevert(ctx, f.ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("отмена запечатанного: %v", err)
	}

	// Прерванный посреди записи откат отменяется.
	d, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m2.ID, Kind: history.RevertDialog})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UndoRevert(ctx, d.ID); err != nil {
		t.Errorf("отмена применяемого: %v", err)
	}
}

// Пометки двух откатов не смешиваются: отмена позднего не возвращает убранное ранним.
func TestRevertMarksDoNotMix(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	id := hstSession(t, s, history.Session{}).ID
	turn := hstTurn(t, s, id)
	m1 := hstSay(t, s, id, turn, "user", `"1"`)
	m2 := hstSay(t, s, id, turn, "user", `"2"`)
	hstSay(t, s, id, turn, "user", `"3"`)
	late, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m2.ID, Kind: history.RevertDialog})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRevert(ctx, late.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SealReverts(ctx, id); err != nil {
		t.Fatal(err)
	}
	early, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m1.ID, Kind: history.RevertDialog})
	if err != nil {
		t.Fatal(err)
	}
	if got := hstReverted(t, s, id); !slices.Equal(got, []int64{early.ID, late.ID, late.ID}) {
		t.Errorf("пометки: %v", got)
	}
	if err := s.UndoRevert(ctx, early.ID); err != nil {
		t.Fatal(err)
	}
	if got := hstReverted(t, s, id); !slices.Equal(got, []int64{0, late.ID, late.ID}) {
		t.Errorf("после отмены раннего: %v", got)
	}
}

func TestRevertBadInput(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	id := hstSession(t, s, history.Session{}).ID
	turn := hstTurn(t, s, id)
	m := hstSay(t, s, id, turn, "user", `"1"`)
	other := hstSession(t, s, history.Session{}).ID
	if _, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m.ID, Kind: "всё"}); err == nil {
		t.Error("неизвестный вид записан")
	}
	if _, err := s.AddRevert(ctx, history.Revert{SessionID: other, Message: m.ID, Kind: history.RevertAll}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("сообщение чужого диалога: %v", err)
	}
	if _, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m.ID + 100, Kind: history.RevertAll}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("неизвестное сообщение: %v", err)
	}
	if err := s.FinishRevert(ctx, 999, ""); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("неизвестный откат: %v", err)
	}
}

// Файл второй версии получает действия и откаты, сообщения остаются.
func TestSchemaTwoGetsReverts(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	s := hstOpen(t, path)
	id := hstSession(t, s, history.Session{}).ID
	turn := hstTurn(t, s, id)
	m := hstSay(t, s, id, turn, "user", `"прежнее"`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE actions; DROP TABLE reverts; ALTER TABLE messages DROP COLUMN reverted_by; PRAGMA user_version = 2"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s = hstOpen(t, path)
	if got := hstReverted(t, s, id); !slices.Equal(got, []int64{0}) {
		t.Errorf("сообщения: %v", got)
	}
	hstAction(t, s, history.Action{SessionID: id, Turn: turn, Message: m.ID, Tool: "write_file"})
	if _, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m.ID, Kind: history.RevertAll}); err != nil {
		t.Error(err)
	}
}
