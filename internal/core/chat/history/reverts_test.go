package history_test

import (
	"context"
	"database/sql"
	"encoding/json"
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
	if _, err := db.Exec("ALTER TABLE sessions DROP COLUMN permissions; DROP TABLE claude_links; ALTER TABLE turns DROP COLUMN model; ALTER TABLE turns DROP COLUMN paid; ALTER TABLE compactions DROP COLUMN model; ALTER TABLE compactions DROP COLUMN paid; ALTER TABLE compactions DROP COLUMN manual; ALTER TABLE compactions DROP COLUMN input_tokens; ALTER TABLE compactions DROP COLUMN output_tokens; DROP TABLE ui_state; DROP TABLE runs; DROP TABLE actions; DROP TABLE reverts; ALTER TABLE messages DROP COLUMN reverted_by; ALTER TABLE compactions DROP COLUMN reverted_by; ALTER TABLE sessions DROP COLUMN effort; PRAGMA user_version = 2"); err != nil {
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

// Откат диалога убирает сжатия, содержащие убранные сообщения; отмена их возвращает.
func TestRevertMarksCompactions(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	id := hstSession(t, s, history.Session{}).ID
	turn := hstTurn(t, s, id)
	m1 := hstSay(t, s, id, turn, "user", `"1"`)
	m2 := hstSay(t, s, id, turn, "user", `"2"`)
	m3 := hstSay(t, s, id, turn, "user", `"3"`)
	for _, up := range []int64{m1.ID, m2.ID, m3.ID} {
		if _, err := s.AddCompaction(ctx, history.Compaction{SessionID: id, UpTo: up, Content: json.RawMessage(`"c"`)}); err != nil {
			t.Fatal(err)
		}
	}
	marks := func() []int64 {
		t.Helper()
		all, err := s.Compactions(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, c := range all {
			out = append(out, c.RevertedBy)
		}
		return out
	}
	f, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m2.ID, Kind: history.RevertFiles})
	if err != nil {
		t.Fatal(err)
	}
	if got := marks(); !slices.Equal(got, []int64{0, 0, 0}) {
		t.Errorf("откат файлов: %v", got)
	}
	if err := s.UndoRevert(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	late, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m3.ID, Kind: history.RevertAll})
	if err != nil {
		t.Fatal(err)
	}
	early, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m2.ID, Kind: history.RevertDialog})
	if err != nil {
		t.Fatal(err)
	}
	if got := marks(); !slices.Equal(got, []int64{0, early.ID, late.ID}) {
		t.Errorf("пометки: %v", got)
	}
	if err := s.UndoRevert(ctx, early.ID); err != nil {
		t.Fatal(err)
	}
	if got := marks(); !slices.Equal(got, []int64{0, 0, late.ID}) {
		t.Errorf("после отмены: %v", got)
	}
	other := hstSession(t, s, history.Session{}).ID
	ot := hstTurn(t, s, other)
	om := hstSay(t, s, other, ot, "user", `"x"`)
	if _, err := s.AddCompaction(ctx, history.Compaction{SessionID: other, UpTo: om.ID, Content: json.RawMessage(`"c"`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m1.ID, Kind: history.RevertAll}); err != nil {
		t.Fatal(err)
	}
	if all, err := s.Compactions(ctx, other); err != nil || all[0].RevertedBy != 0 {
		t.Errorf("чужое сжатие: %+v %v", all, err)
	}
}

// Ответвление копирует живые сообщения до точки и их ходы; исходный диалог не меняется.
func TestForkSession(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	src := hstSession(t, s, history.Session{Title: "исходный", Model: "m", Draft: "черн"}).ID
	t1 := hstTurn(t, s, src)
	m1 := hstSay(t, s, src, t1, "user", `"1"`)
	hstSay(t, s, src, t1, "assistant", `"ответ 1"`)
	hstFinish(t, s, src, t1, history.TurnDone)
	t2 := hstTurn(t, s, src)
	m2 := hstSay(t, s, src, t2, "user", `"2"`)
	hstFinish(t, s, src, t2, history.TurnStopped)
	// Второй ход убран откатом и в ответвление не попадает.
	r, err := s.AddRevert(ctx, history.Revert{SessionID: src, Message: m2.ID, Kind: history.RevertDialog})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishRevert(ctx, r.ID, ""); err != nil {
		t.Fatal(err)
	}
	t3 := hstTurn(t, s, src)
	hstSay(t, s, src, t3, "user", `"3"`)
	hstSay(t, s, src, t3, "assistant", `"ответ 3"`)
	hstFinish(t, s, src, t3, history.TurnLimit)
	t4 := hstTurn(t, s, src)
	m4 := hstSay(t, s, src, t4, "user", `"4"`)
	hstSay(t, s, src, t4, "assistant", `"ответ 4"`)
	hstFinish(t, s, src, t4, history.TurnDone)

	fork, err := s.ForkSession(ctx, src, m4.ID, history.Session{Repo: "/repo", Title: "ветка", Model: "m2", Draft: "4"})
	if err != nil {
		t.Fatal(err)
	}
	if fork.ID == src || fork.ParentID != src || fork.Draft != "4" || fork.Title != "ветка" || fork.Model != "m2" {
		t.Errorf("диалог: %+v", fork)
	}
	if got := hstGet(t, s, fork.ID); got.ParentID != src {
		t.Errorf("прочитан: %+v", got)
	}
	got, err := s.Messages(ctx, fork.ID)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	var turnsOf []int
	for _, m := range got {
		texts = append(texts, string(m.Content))
		turnsOf = append(turnsOf, m.Turn)
		if m.SessionID != fork.ID || m.RevertedBy != 0 || m.ID <= m4.ID {
			t.Errorf("сообщение: %+v", m)
		}
	}
	if !slices.Equal(texts, []string{`"1"`, `"ответ 1"`, `"3"`, `"ответ 3"`}) || !slices.Equal(turnsOf, []int{t1, t1, t3, t3}) {
		t.Errorf("сообщения: %v %v", texts, turnsOf)
	}
	turns, err := s.Turns(ctx, fork.ID)
	if err != nil || len(turns) != 2 || turns[0].Number != t1 || turns[1].Number != t3 || turns[1].State != history.TurnLimit {
		t.Errorf("ходы: %+v %v", turns, err)
	}
	// Следующий ход ответвления идёт после скопированных.
	if n := hstTurn(t, s, fork.ID); n != t3+1 {
		t.Errorf("новый ход: %d", n)
	}
	if all, err := s.Messages(ctx, src); err != nil || len(all) != 7 {
		t.Errorf("исходный: %d %v", len(all), err)
	}
	if _, err := s.ForkSession(ctx, "нет", m1.ID, history.Session{Repo: "/repo"}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("неизвестный диалог: %v", err)
	}
	if _, err := s.ForkSession(ctx, src, m1.ID, history.Session{}); err == nil {
		t.Error("ответвление без репозитория")
	}
	if err := s.DeleteSession(ctx, fork.ID); err != nil {
		t.Fatal(err)
	}
	if all, err := s.Messages(ctx, src); err != nil || len(all) != 7 {
		t.Errorf("исходный после удаления ветки: %d %v", len(all), err)
	}
}

// Откат и его отмена — изменения диалога: от них считается срок хранения снимков.
func TestRevertTouchesSession(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	id := hstSession(t, s, history.Session{}).ID
	turn := hstTurn(t, s, id)
	m := hstSay(t, s, id, turn, "user", `"1"`)
	other := hstSession(t, s, history.Session{}).ID
	was := hstGet(t, s, id).UpdatedAt
	r, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m.ID, Kind: history.RevertFiles})
	if err != nil {
		t.Fatal(err)
	}
	reverted := hstGet(t, s, id).UpdatedAt
	if !reverted.After(was) || !reverted.Equal(r.CreatedAt) {
		t.Errorf("откат: было %v, стало %v", was, reverted)
	}
	otherWas := hstGet(t, s, other).UpdatedAt
	if err := s.UndoRevert(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if got := hstGet(t, s, id).UpdatedAt; !got.After(reverted) {
		t.Errorf("отмена: %v", got)
	}
	if got := hstGet(t, s, other).UpdatedAt; !got.Equal(otherWas) {
		t.Errorf("чужой диалог: %v", got)
	}
}

// DoneReverts — законченные, ещё не запечатанные откаты по порядку.
func TestDoneReverts(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	id := hstSession(t, s, history.Session{}).ID
	turn := hstTurn(t, s, id)
	m := hstSay(t, s, id, turn, "user", `"1"`)
	add := func(kind history.RevertKind, finish bool) history.Revert {
		t.Helper()
		r, err := s.AddRevert(ctx, history.Revert{SessionID: id, Message: m.ID, Kind: kind, Paths: []history.RevertPath{{Path: string(kind)}}})
		if err != nil {
			t.Fatal(err)
		}
		if finish {
			if err := s.FinishRevert(ctx, r.ID, "after"); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	sealed := add(history.RevertFiles, true)
	if err := s.SealReverts(ctx, id); err != nil {
		t.Fatal(err)
	}
	undone := add(history.RevertFiles, true)
	if err := s.UndoRevert(ctx, undone.ID); err != nil {
		t.Fatal(err)
	}
	a := add(history.RevertFiles, true)
	b := add(history.RevertDialog, true)
	add(history.RevertFiles, false)
	got, err := s.DoneReverts(ctx, id)
	if err != nil || len(got) != 2 || got[0].ID != a.ID || got[1].ID != b.ID || got[0].Paths[0].Path != "files" || got[0].After != "after" {
		t.Errorf("DoneReverts: %+v %v (запечатан %d)", got, err, sealed.ID)
	}
}
