package chat_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"path/filepath"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// rvdLast — тело последнего запроса к модели (не сводки).
func rvdLast(t *testing.T, st *chtStand) string {
	t.Helper()
	reqs := st.all()
	for i := len(reqs) - 1; i >= 0; i-- {
		if !chtIsSummary(reqs[i]) {
			chtPaired(t, reqs[i])
			return chtBody(reqs[i])
		}
	}
	t.Fatal("запросов нет")
	return ""
}

func rvdAbsent(t *testing.T, what, body string, words ...string) {
	t.Helper()
	for _, w := range words {
		if strings.Contains(body, w) {
			t.Errorf("%s: есть %q в %.400s", what, w, body)
		}
	}
}

// rvdReverted — число сообщений диалога, убранных откатом.
func rvdReverted(e *chtEnv, id string) (removed, all int) {
	for _, m := range e.open(id).Messages {
		if m.RevertedBy != 0 {
			removed++
		}
		all++
	}
	return removed, all
}

// Сценарий «Файлы и диалог» (и «Откат с Claude»: запрос к любой модели собирается одинаково).
func TestRevertFilesAndDialog(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtText("ответ 1"), chtText("ответ 2"),
		chtCalls(chtCall("w3", "write_file", `{"path":"a.go","content":"a3"}`)), chtText("ответ 3"),
		chtText("ответ 4"), chtText("ответ 5"), chtText("ответ 6"),
	))
	e := chtNew(t, st, nil)
	e.write("a.go", "a0")
	id := e.create()
	for i := 1; i <= 5; i++ {
		rvtTurn(e, id, i, fmt.Sprintf("вопрос %d", i), 0)
	}
	ctx := context.Background()
	msg := rvtUser(e, id, 2)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Revert(ctx, id, msg, history.RevertAll, pre.Files, nil)
	if err != nil || res.Revert.State != history.RevertDone {
		t.Fatalf("откат: %+v %v", res, err)
	}
	if e.read("a.go") != "a0" {
		t.Errorf("a.go %q", e.read("a.go"))
	}
	state := e.open(id)
	if state.Session.Draft != "вопрос 3" {
		t.Errorf("поле ввода: %q", state.Session.Draft)
	}
	for _, m := range state.Messages {
		if (m.ID >= msg) != (m.RevertedBy == res.Revert.ID) {
			t.Errorf("пометка сообщения %d: %d", m.ID, m.RevertedBy)
		}
	}
	rvtTurn(e, id, 6, "новое", 0)
	body := rvdLast(t, st)
	chtContains(t, "запрос после отката", body, "вопрос 1", "ответ 1", "вопрос 2", "ответ 2", "новое")
	rvdAbsent(t, "запрос после отката", body, "вопрос 3", "ответ 3", "a3", "вопрос 4", "вопрос 5", "ответ 5", "files-restored")
	// После следующего сообщения откат не отменить, но убранное читается.
	if _, err := e.svc.Unrevert(ctx, id, nil); err == nil {
		t.Error("отмена после сообщения")
	}
	if removed, all := rvdReverted(e, id); removed != 8 || all != 14 {
		t.Errorf("убрано %d из %d", removed, all)
	}
}

// Сценарий «Передумал»: файлы, сообщения и поле ввода — как до отката.
func TestUnrevertAll(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtText("ответ 1"),
		chtCalls(chtCall("w2", "write_file", `{"path":"a.go","content":"a2"}`)), chtText("ответ 2"),
		chtText("ответ 3"),
	))
	e := chtNew(t, st, nil)
	e.write("a.go", "a0")
	id := e.create()
	rvtTurn(e, id, 1, "вопрос 1", 0)
	rvtTurn(e, id, 2, "вопрос 2", 0)
	ctx := context.Background()
	msg := rvtUser(e, id, 1)
	revert := func() {
		t.Helper()
		pre, err := e.svc.PreviewRevert(ctx, id, msg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Revert(ctx, id, msg, history.RevertAll, pre.Files, nil); err != nil {
			t.Fatal(err)
		}
	}
	revert()
	if res, err := e.svc.Unrevert(ctx, id, nil); err != nil || res.Revert.State != history.RevertUndone {
		t.Fatalf("отмена: %+v %v", res, err)
	}
	if removed, _ := rvdReverted(e, id); removed != 0 || e.read("a.go") != "a2" || e.open(id).Session.Draft != "" {
		t.Errorf("после отмены: убрано %d, a.go %q, поле %q", removed, e.read("a.go"), e.open(id).Session.Draft)
	}
	// Поле ввода, изменённое после отката, отмена не трогает.
	revert()
	e.must(e.svc.SetDraft(ctx, id, "другое"))
	if _, err := e.svc.Unrevert(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	if d := e.open(id).Session.Draft; d != "другое" {
		t.Errorf("поле ввода: %q", d)
	}
	rvtTurn(e, id, 3, "вопрос 3", 0)
	chtContains(t, "запрос после отмены", rvdLast(t, st), "вопрос 2", "a2", "ответ 2", "вопрос 3")
}

// Сценарий «Только диалог»: файлы прежние, следующий запрос без убранного.
func TestRevertDialogOnly(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("ответ 1"),
		chtText("ответ 2"),
	))
	e := chtNew(t, st, nil)
	e.write("a.go", "a0")
	id := e.create()
	rvtTurn(e, id, 1, "вопрос 1", 0)
	ctx := context.Background()
	msg := rvtUser(e, id, 0)
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertDialog, nil, nil); err != nil {
		t.Fatal(err)
	}
	if e.read("a.go") != "a1" || e.open(id).Session.Draft != "вопрос 1" {
		t.Errorf("a.go %q, поле %q", e.read("a.go"), e.open(id).Session.Draft)
	}
	rvtTurn(e, id, 2, "заново", 0)
	body := rvdLast(t, st)
	chtContains(t, "запрос", body, "заново")
	rvdAbsent(t, "запрос", body, "вопрос 1", "ответ 1", "a1", "files-restored")
}

// Сценарий «Только файлы»: сообщения остались, следующий ход знает, какие файлы возвращены.
func TestRevertFilesNote(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`), chtCall("w2", "write_file", `{"path":"c.go","content":"c1"}`)),
		chtText("ответ 1"), chtText("ответ 2"), chtText("ответ 3"),
	))
	e := chtNew(t, st, nil)
	e.write("a.go", "a0")
	id := e.create()
	rvtTurn(e, id, 1, "вопрос 1", 0)
	ctx := context.Background()
	msg := rvtUser(e, id, 0)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil); err != nil {
		t.Fatal(err)
	}
	if removed, _ := rvdReverted(e, id); removed != 0 || e.read("a.go") != "a0" || e.open(id).Session.Draft != "" {
		t.Errorf("убрано %d, a.go %q, поле %q", removed, e.read("a.go"), e.open(id).Session.Draft)
	}
	rvtTurn(e, id, 2, "дальше", 0)
	reqs := st.all()
	chtContains(t, "сообщение после отката файлов", reqs[len(reqs)-1].last(), "дальше", "files-restored", "- a.go\\n", "- c.go (removed)")
	chtContains(t, "история диалога", rvdLast(t, st), "вопрос 1", "a1", "ответ 1")
	rvtTurn(e, id, 3, "ещё", 0)
	reqs = st.all()
	if last := reqs[len(reqs)-1].last(); strings.Contains(last, "files-restored") {
		t.Errorf("заметка повторена: %s", last)
	}
	if _, err := e.svc.Unrevert(ctx, id, nil); err == nil {
		t.Error("отмена после сообщения")
	}
}

// Сценарий «Откат до места сжатия»: модель не получает сжатие с убранными ходами.
func TestRevertPastCompaction(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if chtIsSummary(r) {
			return chtText("СВОДКА")
		}
		return chtText(chtLong("ответ"))
	})
	e := chtNew(t, st, nil)
	id := e.create()
	for i := 1; i <= 5; i++ {
		rvtTurn(e, id, i, fmt.Sprintf("вопрос %d", i), 0)
	}
	ctx := context.Background()
	e.must(e.svc.Compact(ctx, id))
	msg := rvtUser(e, id, 2)
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertDialog, nil, nil); err != nil {
		t.Fatal(err)
	}
	if c := e.open(id).Compactions; len(c) != 1 || c[0].RevertedBy == 0 {
		t.Errorf("сжатие: %+v", c)
	}
	rvtTurn(e, id, 6, "новое", 0)
	body := rvdLast(t, st)
	chtContains(t, "запрос после отката", body, "вопрос 1", "вопрос 2", "новое")
	rvdAbsent(t, "запрос после отката", body, "СВОДКА", "вопрос 3", "вопрос 5")

	// Отмена отката возвращает и сжатие.
	msg = rvtUser(e, id, 5)
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertDialog, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Unrevert(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	rvtTurn(e, id, 7, "ещё", 0)
	chtContains(t, "запрос после отмены", rvdLast(t, st), "вопрос 1", "новое", "ещё")
}

// Сценарий «Ответвление»: новый диалог с первыми ходами; его откат не трогает правки исходного.
func TestFork(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("ответ 1"),
		chtText("ответ 2"), chtText("ответ 3"),
		chtCalls(chtCall("w4", "write_file", `{"path":"b.go","content":"b1"}`)), chtText("в ветке готово"),
	))
	e := chtNew(t, st, nil)
	e.write("a.go", "a0")
	e.write("b.go", "b0")
	id := e.create()
	for i := 1; i <= 3; i++ {
		rvtTurn(e, id, i, fmt.Sprintf("вопрос %d", i), 0)
	}
	ctx := context.Background()
	msg := rvtUser(e, id, 2)
	if _, err := e.svc.Fork(ctx, id, msg+1); err == nil {
		t.Error("ответвление от ответа модели")
	}
	before := len(e.open(id).Messages)
	fork, err := e.svc.Fork(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	state := e.open(fork.ID)
	src := e.open(id).Session
	if state.Session.ParentID != id || state.Session.Draft != "вопрос 3" || state.Session.Repo != src.Repo || state.Session.Title != src.Title || src.Title == "" {
		t.Errorf("ответвление: %+v", state.Session)
	}
	if got := len(state.Messages); got != before-2 {
		t.Errorf("сообщений в ответвлении %d, в исходном %d", got, before)
	}
	if len(e.open(id).Messages) != before || e.read("a.go") != "a1" {
		t.Error("исходный диалог или файлы изменились")
	}
	rvtTurn(e, fork.ID, 3, "в ветке", 0)
	body := rvdLast(t, st)
	chtContains(t, "запрос ответвления", body, "вопрос 1", "вопрос 2", "в ветке")
	rvdAbsent(t, "запрос ответвления", body, "вопрос 3", "ответ 3")
	first := rvtUser(e, fork.ID, 0)
	pre, err := e.svc.PreviewRevert(ctx, fork.ID, first)
	if err != nil {
		t.Fatal(err)
	}
	if got := rvtFiles(pre.Files); !maps(got, map[string]snapshot.PathState{"b.go": snapshot.Clean}) {
		t.Fatalf("откат ответвления: %v", got)
	}
	if _, err := e.svc.Revert(ctx, fork.ID, first, history.RevertAll, pre.Files, nil); err != nil {
		t.Fatal(err)
	}
	if e.read("a.go") != "a1" || e.read("b.go") != "b0" {
		t.Errorf("a.go %q, b.go %q", e.read("a.go"), e.read("b.go"))
	}
}

// Во время хода ответвление недоступно.
func TestForkBusy(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtText("ответ"), chtCalls(chtTerminal("t1", "touch x")), chtText("ещё"))
	rvtTurn(e, id, 1, "раз", 0)
	msg := rvtUser(e, id, 0)
	e.send(id, "два")
	e.card(id, 1)
	if _, err := e.svc.Fork(context.Background(), id, msg); !errors.Is(err, chat.ErrBusy) {
		t.Errorf("ответвление во время хода: %v", err)
	}
}

// Сжатие после отката не берёт убранного, а отмена отката возвращает его в запрос.
func TestCompactAfterRevert(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if chtIsSummary(r) {
			return chtText("СВОДКА")
		}
		return chtText(chtLong("ответ"))
	})
	e := chtNew(t, st, nil)
	id := e.create()
	for i := 1; i <= 6; i++ {
		rvtTurn(e, id, i, fmt.Sprintf("вопрос %d", i), 0)
	}
	ctx := context.Background()
	msg := rvtUser(e, id, 5)
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertDialog, nil, nil); err != nil {
		t.Fatal(err)
	}
	e.must(e.svc.Compact(ctx, id))
	reqs := st.all()
	if summary := reqs[len(reqs)-1]; !chtIsSummary(summary) || strings.Contains(chtBody(summary), "вопрос 6") {
		t.Errorf("запрос сводки: %.300s", chtBody(summary))
	}
	if c := e.open(id).Compactions; len(c) != 1 || c[0].UpTo >= msg {
		t.Errorf("сжатие: %+v", c)
	}
	if _, err := e.svc.Unrevert(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	rvtTurn(e, id, 7, "вопрос 7", 0)
	chtContains(t, "запрос после отмены", rvdLast(t, st), "СВОДКА", "вопрос 6", "вопрос 7")
}

// Скилл, вставленный в убранное сообщение, вставляется снова: модель его больше не видит.
func TestRevertSkillAgain(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := chtNew(t, st, func(o *chat.Options) {
		o.SkillRoots = func(repo string) []skills.Root {
			return []skills.Root{{Label: "claude", Dir: filepath.Join(repo, ".claude", "skills")}}
		}
	})
	chtSkill(t, e.path(".claude/skills"), "lint", "triggers: [линтер]\n", "ТЕЛО-LINT")
	id := e.create()
	rvtTurn(e, id, 1, "привет", 0)
	rvtTurn(e, id, 2, "запусти линтер", 0)
	if _, err := e.svc.Revert(context.Background(), id, rvtUser(e, id, 1), history.RevertDialog, nil, nil); err != nil {
		t.Fatal(err)
	}
	rvtTurn(e, id, 3, "запусти линтер", 0)
	reqs := st.all()
	chtContains(t, "скилл после отката", reqs[len(reqs)-1].last(), "ТЕЛО-LINT")
}

// Заполнение контекста после отката — по последнему оставшемуся ответу.
func TestRevertContextUse(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtReply{blocks: chtText("1").blocks, input: 1000}, chtReply{blocks: chtText("2").blocks, input: 50000}))
	e := chtNew(t, st, nil)
	e.window = 200000
	id := e.create()
	rvtTurn(e, id, 1, "раз", 0)
	used := e.open(id).Context.Used
	rvtTurn(e, id, 2, "два", 0)
	if e.open(id).Context.Used <= used {
		t.Fatalf("заполнение не выросло: %d", e.open(id).Context.Used)
	}
	if _, err := e.svc.Revert(context.Background(), id, rvtUser(e, id, 1), history.RevertDialog, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := e.open(id).Context.Used; got != used {
		t.Errorf("заполнение после отката: %d, ждали %d", got, used)
	}
}

// Несколько откатов до сообщения: заметка называет пути всех откатов файлов.
func TestRevertFilesNoteAccumulates(t *testing.T) {
	t.Parallel()
	for _, then := range []history.RevertKind{history.RevertFiles, history.RevertDialog} {
		t.Run(string(then), func(t *testing.T) {
			st := chtNewStand(t, chtSteps(
				chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("ответ 1"),
				chtCalls(chtCall("w2", "write_file", `{"path":"c.go","content":"c1"}`), chtCall("w3", "write_file", `{"path":"a.go","content":"a2"}`)), chtText("ответ 2"),
				chtText("ответ 3"),
			))
			e := chtNew(t, st, nil)
			e.write("a.go", "a0")
			id := e.create()
			rvtTurn(e, id, 1, "вопрос 1", 0)
			rvtTurn(e, id, 2, "вопрос 2", 0)
			ctx := context.Background()
			second := rvtUser(e, id, 1)
			pre, err := e.svc.PreviewRevert(ctx, id, second)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.Revert(ctx, id, second, history.RevertFiles, pre.Files, nil); err != nil {
				t.Fatal(err)
			}
			want := []string{"- c.go (removed)", "- a.go\\n"}
			if then == history.RevertFiles {
				first := rvtUser(e, id, 0)
				if pre, err = e.svc.PreviewRevert(ctx, id, first); err != nil {
					t.Fatal(err)
				}
				if _, err := e.svc.Revert(ctx, id, first, history.RevertFiles, pre.Files, nil); err != nil {
					t.Fatal(err)
				}
			} else if _, err := e.svc.Revert(ctx, id, second, history.RevertDialog, nil, nil); err != nil {
				t.Fatal(err)
			}
			rvtTurn(e, id, 3, "дальше", 0)
			reqs := st.all()
			last := reqs[len(reqs)-1].last()
			chtContains(t, "заметка", last, append(want, "files-restored")...)
			if strings.Count(last, "- a.go") != 1 {
				t.Errorf("путь повторён: %s", last)
			}
		})
	}
}
