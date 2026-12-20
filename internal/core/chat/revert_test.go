package chat_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// rvtTurn — ход n: сообщение text, каждой карточке команды — согласие; ждёт конца хода.
func rvtTurn(e *chtEnv, id string, n int, text string, cards int) history.Turn {
	e.t.Helper()
	e.send(id, text)
	for i := range cards {
		p := e.card(id, i+1+rvtCards(e, id, n))
		e.must(e.svc.Decide(context.Background(), id, p.ID, chat.Decision{Allow: true}))
	}
	return e.ended(id, n)
}

// rvtCards — карточки диалога до хода n.
func rvtCards(e *chtEnv, id string, n int) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	count := 0
	for _, ev := range e.events {
		if ev.SessionID == id && ev.Kind == chat.EventPending && ev.Pending.Turn < n {
			count++
		}
	}
	return count
}

// rvtUser — id n-го (с нуля) сообщения пользователя диалога.
func rvtUser(e *chtEnv, id string, n int) int64 {
	e.t.Helper()
	for _, m := range e.open(id).Messages {
		if m.Role == "user" && !strings.Contains(string(m.Content), `"tool_result"`) {
			if n == 0 {
				return m.ID
			}
			n--
		}
	}
	e.t.Fatalf("нет сообщения пользователя %d", n)
	return 0
}

func rvtFiles(plan []snapshot.PathPlan) map[string]snapshot.PathState {
	out := map[string]snapshot.PathState{}
	for _, f := range plan {
		out[f.Path] = f.State
	}
	return out
}

func rvtEnv(t *testing.T, replies ...chtReply) (*chtEnv, string) {
	t.Helper()
	e := chtNew(t, chtNewStand(t, chtSteps(replies...)), nil)
	e.write("a.go", "a0")
	e.write("b.go", "b0")
	return e, e.create()
}

// Сценарий «Изменение командой терминала»: откат убирает созданное, возвращает изменённое и удалённое.
func TestRevertCommand(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t,
		chtCalls(chtTerminal("t0", "go version"), chtTerminal("t1", "touch gen.go && printf a1 > a.go && rm b.go")), chtText("готово"))
	rvtTurn(e, id, 1, "сгенерируй", 1)
	msg := rvtUser(e, id, 0)
	ctx := context.Background()
	// Команда, ничего не изменившая, действием не записана.
	if acts, err := e.store.Actions(ctx, id, 0); err != nil || len(acts) != 1 || acts[0].Tool != "terminal" {
		t.Errorf("действия: %+v %v", acts, err)
	}
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]snapshot.PathState{"a.go": snapshot.Clean, "b.go": snapshot.Clean, "gen.go": snapshot.Clean}
	if got := rvtFiles(pre.Files); !maps(got, want) || pre.Unavailable != "" || pre.HeadMoved {
		t.Fatalf("превью: %+v", pre)
	}
	chtContains(t, "диф", pre.Patch, "a.go", "-a1", "+a0", "b.go", "gen.go")
	res, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 || len(res.Kept) != 0 || len(res.Written) != 3 || res.Revert.State != history.RevertDone {
		t.Errorf("итог: %+v", res)
	}
	if e.read("a.go") != "a0" || e.read("b.go") != "b0" || !strings.HasPrefix(e.read("gen.go"), "<") {
		t.Errorf("файлы: a %q b %q gen %q", e.read("a.go"), e.read("b.go"), e.read("gen.go"))
	}
	// Отмена возвращает правки команды.
	if res, err = e.svc.Unrevert(ctx, id, nil); err != nil || len(res.Written) != 3 {
		t.Fatalf("отмена: %+v %v", res, err)
	}
	if e.read("a.go") != "a1" || !strings.HasPrefix(e.read("b.go"), "<") || e.read("gen.go") != "" {
		t.Errorf("после отмены: a %q b %q gen %q", e.read("a.go"), e.read("b.go"), e.read("gen.go"))
	}
	if st := e.open(id); st.Revert == nil || st.Revert.State != history.RevertUndone {
		t.Errorf("состояние отката: %+v", st.Revert)
	}
}

func maps(a, b map[string]snapshot.PathState) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// Сценарии «Чужие правки не теряются» и «Файл изменили после показа списка».
func TestRevertKeepsForeignEdits(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`), chtCall("w2", "write_file", `{"path":"b.go","content":"b1"}`),
			chtCall("w3", "write_file", `{"path":"c.go","content":"c1"}`)),
		chtText("первый"),
		chtCalls(chtCall("w4", "write_file", `{"path":"c.go","content":"c2"}`)), chtText("второй"),
	)
	rvtTurn(e, id, 1, "раз", 0)
	e.write("c.go", "user") // пользователь между действиями диалога
	rvtTurn(e, id, 2, "два", 0)
	e.write("b.go", "user") // пользователь после диалога

	// Другой диалог того же проекта.
	other := e.create()
	ctx := context.Background()
	e.write("d.go", "d0")
	msg := rvtUser(e, id, 0)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]snapshot.PathState{"a.go": snapshot.Clean, "b.go": snapshot.ChangedAfter, "c.go": snapshot.ChangedBetween}
	if got := rvtFiles(pre.Files); !maps(got, want) {
		t.Fatalf("превью: %v", got)
	}
	_ = other
	e.write("a.go", "late") // изменён после показа списка
	res, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(res.Kept)
	if !slices.Equal(res.Kept, []string{"a.go", "b.go", "c.go"}) || len(res.Written) != 0 {
		t.Errorf("итог: %+v", res)
	}
	if e.read("a.go") != "late" || e.read("b.go") != "user" || e.read("c.go") != "c2" || e.read("d.go") != "d0" {
		t.Errorf("файлы: %q %q %q %q", e.read("a.go"), e.read("b.go"), e.read("c.go"), e.read("d.go"))
	}
	// Отменить нечего; следующий откат с явным выбором перезаписывает.
	if _, err := e.svc.Unrevert(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	pre, err = e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	res, err = e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, []string{"b.go"})
	if err != nil {
		t.Fatal(err)
	}
	if e.read("b.go") != "b0" || e.read("a.go") != "late" || e.read("c.go") != "c2" {
		t.Errorf("явный выбор: a %q b %q c %q, итог %+v", e.read("a.go"), e.read("b.go"), e.read("c.go"), res)
	}
}

// Сценарий «Правка между откатом и отменой».
func TestUnrevertKeepsEditsAfterRevert(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`), chtCall("w2", "write_file", `{"path":"b.go","content":"b1"}`)),
		chtText("готово"),
	)
	rvtTurn(e, id, 1, "раз", 0)
	ctx := context.Background()
	msg := rvtUser(e, id, 0)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil); err != nil {
		t.Fatal(err)
	}
	e.write("a.go", "user")
	res, err := e.svc.Unrevert(ctx, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Kept, []string{"a.go"}) || e.read("a.go") != "user" || e.read("b.go") != "b1" {
		t.Errorf("итог %+v, a %q b %q", res, e.read("a.go"), e.read("b.go"))
	}
	// Повторный откат после отмены учитывает и откат, и отмену: чужим ничего не считает.
	pre, err = e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	if got := rvtFiles(pre.Files); !maps(got, map[string]snapshot.PathState{"a.go": snapshot.ChangedAfter, "b.go": snapshot.Clean}) {
		t.Errorf("превью после отмены: %v", got)
	}
}

// Сценарий «Сбой посреди отката»: видно, что возвращено; после перезапуска — повторить или отменить.
func TestRevertFailureAndRecovery(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	for _, finish := range []string{"retry", "cancel", "edited"} {
		t.Run(finish, func(t *testing.T) {
			e, id := rvtEnv(t,
				chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`), chtCall("w2", "write_file", `{"path":"locked/x.go","content":"x1"}`)),
				chtText("готово"),
			)
			e.must(os.Mkdir(e.path("locked"), 0o755))
			e.write("locked/x.go", "x0")
			rvtTurn(e, id, 1, "раз", 0)
			ctx := context.Background()
			msg := rvtUser(e, id, 0)
			pre, err := e.svc.PreviewRevert(ctx, id, msg)
			if err != nil {
				t.Fatal(err)
			}
			e.must(os.Chmod(e.path("locked"), 0o555))
			t.Cleanup(func() { _ = os.Chmod(e.path("locked"), 0o755) })
			res, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(res.Written, []string{"a.go"}) || len(res.Failed) != 1 || res.Failed[0].Path != "locked/x.go" || res.Revert.State != history.RevertApplying {
				t.Fatalf("сбой: %+v", res)
			}
			// Новый откат, пока прежний не доведён, — ошибка.
			if _, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil); err == nil {
				t.Error("второй откат поверх незаконченного")
			}
			// И сообщение тоже: иначе файлы остались бы наполовину возвращёнными.
			if err := e.svc.Send(ctx, id, "дальше"); err == nil || len(e.open(id).Turns) != 1 {
				t.Errorf("сообщение поверх незаконченного отката: %v", err)
			}
			e.restart()
			st := e.open(id)
			if st.Revert == nil || st.Revert.State != history.RevertApplying || len(st.Revert.Paths) != 2 {
				t.Fatalf("после перезапуска: %+v", st.Revert)
			}
			e.must(os.Chmod(e.path("locked"), 0o755))
			// Пользователь сам поправил невозвращённый файл: повтор его не трогает.
			if finish == "edited" {
				e.write("locked/x.go", "мой")
				res, err = e.svc.RetryRevert(ctx, id)
				if err != nil || !slices.Equal(res.Written, []string{"a.go"}) || !slices.Equal(res.Kept, []string{"locked/x.go"}) || e.read("locked/x.go") != "мой" {
					t.Fatalf("повтор после правки: %+v %v, x %q", res, err, e.read("locked/x.go"))
				}
				return
			}
			if finish == "retry" {
				res, err = e.svc.RetryRevert(ctx, id)
				if err != nil || !slices.Equal(res.Written, []string{"a.go", "locked/x.go"}) || res.Revert.State != history.RevertDone {
					t.Fatalf("повтор: %+v %v", res, err)
				}
				if e.read("a.go") != "a0" || e.read("locked/x.go") != "x0" {
					t.Errorf("файлы: %q %q", e.read("a.go"), e.read("locked/x.go"))
				}
				return
			}
			if res, err = e.svc.Unrevert(ctx, id, nil); err != nil {
				t.Fatal(err)
			}
			if e.read("a.go") != "a1" || e.read("locked/x.go") != "x1" || !slices.Equal(res.Written, []string{"a.go"}) {
				t.Errorf("отмена: a %q x %q, %+v", e.read("a.go"), e.read("locked/x.go"), res)
			}
		})
	}
}

// Во время хода откат недоступен.
func TestRevertBusy(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("готово"),
		chtCalls(chtTerminal("t1", "touch x && touch y")), chtText("ещё"),
	)
	rvtTurn(e, id, 1, "раз", 0)
	msg := rvtUser(e, id, 0)
	e.send(id, "два")
	e.card(id, 1)
	ctx := context.Background()
	if _, err := e.svc.PreviewRevert(ctx, id, msg); !errors.Is(err, chat.ErrBusy) {
		t.Errorf("превью: %v", err)
	}
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, nil, nil); !errors.Is(err, chat.ErrBusy) {
		t.Errorf("откат: %v", err)
	}
	if _, err := e.svc.Unrevert(ctx, id, nil); !errors.Is(err, chat.ErrBusy) {
		t.Errorf("отмена: %v", err)
	}
}

// Сообщение для отката — своё сообщение пользователя этого диалога.
func TestRevertBadMessage(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtText("ответ"))
	rvtTurn(e, id, 1, "раз", 0)
	other := e.create()
	ctx := context.Background()
	msgs := e.open(id).Messages
	if _, err := e.svc.PreviewRevert(ctx, other, msgs[0].ID); err == nil {
		t.Error("чужое сообщение")
	}
	if _, err := e.svc.Revert(ctx, id, msgs[1].ID, history.RevertAll, nil, nil); err == nil {
		t.Error("ответ модели")
	}
}

// Сценарий «Снимок не удался»: действие не исполняется, модель и окно видят причину.
func TestSnapshotBeforeFails(t *testing.T) {
	t.Parallel()
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("понял")))
	e := chtNew(t, st, func(o *chat.Options) { o.SnapshotRoot = filepath.Join(blocker, "snapshots") })
	e.write("a.go", "a0")
	id := e.create()
	rvtTurn(e, id, 1, "раз", 0)
	if e.read("a.go") != "a0" {
		t.Errorf("действие исполнено: %q", e.read("a.go"))
	}
	chtContains(t, "запрос", st.all()[1].last(), "snapshot")
	e.wait(id, 1, "предупреждение", func(ev chat.Event) bool {
		return ev.Kind == chat.EventNotice && strings.Contains(ev.Notice, "snapshot")
	})
}

// Сценарий «Снимок после действия не удался»: ход стоит, откат не возвращает файлы без явного выбора.
func TestSnapshotAfterFails(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root читает индекс без прав")
	}
	root := filepath.Join(t.TempDir(), "snapshots")
	st := chtNewStand(t, chtSteps(chtCalls(chtTerminal("t1", "printf a1 > a.go && chmod 000 '"+root+"'/*.git/index")),
		chtCalls(chtCall("w2", "write_file", `{"path":"b.go","content":"b1"}`)), chtText("дальше")))
	e := chtNew(t, st, func(o *chat.Options) { o.SnapshotRoot = root })
	e.write("a.go", "a0")
	e.write("b.go", "b0")
	id := e.create()
	turn := rvtTurn(e, id, 1, "раз", 1)
	if turn.State != history.TurnFailed || !strings.Contains(turn.Reason, "snapshot") {
		t.Errorf("ход: %+v", turn)
	}
	if len(st.all()) != 1 {
		t.Errorf("после сбоя снимка модель спрошена ещё раз")
	}
	indexes, _ := filepath.Glob(filepath.Join(root, "*.git", "index"))
	for _, p := range indexes {
		e.must(os.Chmod(p, 0o600))
	}
	rvtTurn(e, id, 2, "два", 0)
	ctx := context.Background()
	msg := rvtUser(e, id, 0)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	if got := rvtFiles(pre.Files); !maps(got, map[string]snapshot.PathState{"a.go": snapshot.Unknown, "b.go": snapshot.Clean}) {
		t.Fatalf("превью: %v", got)
	}
	if res, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil); err != nil || e.read("a.go") != "a1" || e.read("b.go") != "b0" || !slices.Equal(res.Kept, []string{"a.go"}) {
		t.Errorf("без выбора: %+v %v, a %q", res, err, e.read("a.go"))
	}
}

// Коммит после выбранного сообщения: предупреждение, HEAD и ветки остаются.
func TestRevertKeepsGitHistory(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("готово"))
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = e.root
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "init")
	rvtTurn(e, id, 1, "раз", 0)
	git("commit", "-qam", "после диалога")
	git("branch", "fibe/x")
	head := git("rev-parse", "HEAD")
	ctx := context.Background()
	msg := rvtUser(e, id, 0)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil || !pre.HeadMoved {
		t.Fatalf("превью: %+v %v", pre, err)
	}
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil); err != nil {
		t.Fatal(err)
	}
	if git("rev-parse", "HEAD") != head || git("rev-parse", "fibe/x") != head || e.read("a.go") != "a0" {
		t.Error("откат тронул историю git или не вернул файл")
	}
	if status := git("status", "--porcelain"); status != "M a.go" {
		t.Errorf("статус: %q", status)
	}
}

// Сценарий «Игнорируемый файл»: записанный инструментом правки возвращается, изменённый командой — нет.
func TestRevertIgnoredFiles(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"config.local.yaml","content":"new"}`), chtTerminal("t1", "printf new > dist/app.js")),
		chtText("готово"))
	e.write(".gitignore", "*.local.yaml\ndist/\n")
	e.must(os.Mkdir(e.path("dist"), 0o755))
	e.write("dist/app.js", "old")
	e.write("config.local.yaml", "old")
	rvtTurn(e, id, 1, "раз", 1)
	ctx := context.Background()
	msg := rvtUser(e, id, 0)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	if got := rvtFiles(pre.Files); !maps(got, map[string]snapshot.PathState{"config.local.yaml": snapshot.Clean}) {
		t.Fatalf("превью: %v", got)
	}
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil); err != nil {
		t.Fatal(err)
	}
	if e.read("config.local.yaml") != "old" || e.read("dist/app.js") != "new" {
		t.Errorf("config %q, dist %q", e.read("config.local.yaml"), e.read("dist/app.js"))
	}
}

// Остановленная команда записывается со снимком после: её правки откатываются.
func TestStopKeepsActionSnapshot(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtCalls(chtTerminal("t1", "printf a1 > a.go; sleep 30")), chtText("не дойдёт"))
	e.send(id, "раз")
	p := e.card(id, 1)
	ctx := context.Background()
	e.must(e.svc.Decide(ctx, id, p.ID, chat.Decision{Allow: true}))
	for e.read("a.go") != "a1" {
		time.Sleep(10 * time.Millisecond)
	}
	e.must(e.svc.Stop(ctx, id))
	acts, err := e.store.Actions(ctx, id, 0)
	if err != nil || len(acts) != 1 || acts[0].After == "" {
		t.Fatalf("действия: %+v %v", acts, err)
	}
	pre, err := e.svc.PreviewRevert(ctx, id, rvtUser(e, id, 0))
	if err != nil || !maps(rvtFiles(pre.Files), map[string]snapshot.PathState{"a.go": snapshot.Clean}) {
		t.Errorf("превью: %+v %v", pre, err)
	}
}

// Откат, затем новая правка того же файла, затем откат к тому же месту: правки отката — не чужие.
func TestRevertAfterRevert(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("1"),
		chtCalls(chtCall("w2", "write_file", `{"path":"a.go","content":"a2"}`)), chtText("2"),
	)
	rvtTurn(e, id, 1, "раз", 0)
	ctx := context.Background()
	msg := rvtUser(e, id, 0)
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil); err != nil {
		t.Fatal(err)
	}
	rvtTurn(e, id, 2, "два", 0)
	if pre, err = e.svc.PreviewRevert(ctx, id, msg); err != nil {
		t.Fatal(err)
	}
	if got := rvtFiles(pre.Files); !maps(got, map[string]snapshot.PathState{"a.go": snapshot.Clean}) {
		t.Fatalf("превью: %v", got)
	}
	if res, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, nil); err != nil || e.read("a.go") != "a0" {
		t.Errorf("откат: %+v %v, a %q", res, err, e.read("a.go"))
	}
}

// Выбранная к перезаписи чужая правка, изменённая ещё раз после показа, остаётся.
func TestRevertOverwriteChangedAgain(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtCalls(chtCall("w1", "write_file", `{"path":"b.go","content":"b1"}`)), chtText("готово"))
	rvtTurn(e, id, 1, "раз", 0)
	ctx := context.Background()
	msg := rvtUser(e, id, 0)
	e.write("b.go", "пользователь")
	pre, err := e.svc.PreviewRevert(ctx, id, msg)
	if err != nil || !maps(rvtFiles(pre.Files), map[string]snapshot.PathState{"b.go": snapshot.ChangedAfter}) {
		t.Fatalf("превью: %+v %v", pre, err)
	}
	e.write("b.go", "пользователь ещё раз")
	res, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, []string{"b.go"})
	if err != nil || e.read("b.go") != "пользователь ещё раз" || !slices.Equal(res.Kept, []string{"b.go"}) {
		t.Errorf("откат: %+v %v, b %q", res, err, e.read("b.go"))
	}
	// Показанная и не менявшаяся чужая правка по явному выбору перезаписывается.
	if pre, err = e.svc.PreviewRevert(ctx, id, msg); err != nil {
		t.Fatal(err)
	}
	if res, err := e.svc.Revert(ctx, id, msg, history.RevertFiles, pre.Files, []string{"b.go"}); err != nil || e.read("b.go") != "b0" {
		t.Errorf("перезапись: %+v %v, b %q", res, err, e.read("b.go"))
	}
}
