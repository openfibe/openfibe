package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/run"
)

// isolate-chat-session-worktrees: постоянные копии диалогов Git-проекта.

// wtEnv — сервис с хранилищем копий *wt; пустое *wt после restart — прежний режим.
func wtEnv(t *testing.T, st *chtStand, more func(*chat.Options)) (*chtEnv, *swmEngine, *string) {
	t.Helper()
	wt := new(string)
	*wt = filepath.Join(t.TempDir(), "worktrees")
	g := &swmEngine{}
	e := chtNew(t, st, func(o *chat.Options) {
		o.WorktreeRoot = *wt
		o.Swarm = g
		if more != nil {
			more(o)
		}
		if o.Reviewer == nil {
			reviewOptions(o, &specStub{})
		}
	})
	// Платная модель: итог ручного прогона роя не начинает ход сам (как swmNew).
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		p := cfg.Profiles["local"]
		p.Lane = config.LanePaid
		cfg.Profiles["local"] = p
		return cfg, err
	}
	e.restart()
	return e, g, wt
}

// wtGit — git в каталоге dir с подписью и дополнительным окружением env.
func wtGit(e *chtEnv, dir string, env ...string) func(args ...string) string {
	return func(args ...string) string {
		e.t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"), env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			e.t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
}

func wtTree(e *chtEnv, id string) history.Tree {
	e.t.Helper()
	tr, err := e.store.Tree(context.Background(), id)
	e.must(err)
	return tr
}

func wtSave(e *chtEnv, tr history.Tree) {
	e.t.Helper()
	_, err := e.store.SaveTree(context.Background(), tr)
	e.must(err)
}

func wtRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wtWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wtGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s: %v", path, err)
	}
}

// wtUser — свои сообщения пользователя диалога по порядку.
func wtUser(e *chtEnv, id string) []history.Message {
	var out []history.Message
	for _, m := range e.open(id).Messages {
		if m.Role == "user" && !strings.Contains(string(m.Content), "tool_result") {
			out = append(out, m)
		}
	}
	return out
}

func wtErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("нужна ошибка %q, получено %v", want, err)
	}
}

// 1.3, 2.1: два диалога сразу, повтор одного запроса, выбор без записи на диске,
// перенос из B не ждёт прогона роя в A.
func TestWorktreeConcurrentCreate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g, wt := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	dir := *wt
	git := swmGit(e)
	head := git("rev-parse", "HEAD")
	ids, errs := make([]string, 2), make([]error, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			x, err := e.svc.Create(ctx, e.root)
			ids[i], errs[i] = x.ID, err
		}()
	}
	wg.Wait()
	e.must(errs[0])
	e.must(errs[1])
	a, b := viewTree(e, ids[0], "status", ""), viewTree(e, ids[1], "status", "")
	if a.State != "ready" || b.State != "ready" || a.Root == b.Root || a.Branch == b.Branch || a.Base != head || b.Base != head {
		t.Fatal(a, b)
	}

	// Старый диалог: до выбора на диске ничего не появляется, ход не начинается.
	*wt = ""
	e.restart()
	old := e.create()
	*wt = dir
	e.restart()
	trees := git("worktree", "list", "--porcelain")
	v := viewTree(e, old, "status", "")
	if v.State != "choose" || v.Source != e.root || v.Base != head || v.Token == "" {
		t.Fatal(v)
	}
	changes, err := e.svc.SessionChanges(ctx, old)
	e.must(err)
	if !strings.Contains(changes.Unavailable, "choose a base") {
		t.Fatal(changes)
	}
	wtErr(t, e.svc.Send(ctx, old, "go"), "choose a base")
	if len(e.open(old).Messages) != 0 || git("worktree", "list", "--porcelain") != trees {
		t.Fatal("выбор изменил историю или регистрации")
	}
	// Повтор одного подтверждения: одна копия и одна ветка.
	views, errs := make([]chat.TreeView, 2), make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			views[i], errs[i] = e.svc.Worktree(ctx, old, "create", v.Token, nil)
		}()
	}
	wg.Wait()
	e.must(errs[0])
	e.must(errs[1])
	if views[0].Root == "" || views[0].Root != views[1].Root || git("branch", "--list", "fibe/session-"+old) == "" {
		t.Fatal(views)
	}
	e.restart()
	if again := viewTree(e, old, "create", ""); again.Root != views[0].Root || again.State != "ready" {
		t.Fatal(again)
	}

	// Рой A идёт, перенос из B проходит без взаимной блокировки.
	g.set(swmHold)
	r := swmPropose(e, ids[0], "hold")
	e.must(e.svc.ConfirmSwarm(ctx, ids[0], r.ID))
	swmWaitRun(e, ids[0], r.ID, history.RunRunning)
	wtWrite(t, filepath.Join(b.Root, "fromB.txt"), "B")
	done := make(chan error, 1)
	go func() {
		p, err := e.svc.Worktree(ctx, ids[1], "preview", "", nil)
		if err == nil {
			_, err = e.svc.Worktree(ctx, ids[1], "apply", p.Token, nil)
		}
		done <- err
	}()
	select {
	case err := <-done:
		e.must(err)
	case <-time.After(20 * time.Second):
		t.Fatal("перенос ждёт прогона другого диалога")
	}
	if e.read("fromB.txt") != "B" {
		t.Fatal("перенос не дошёл")
	}
	_, err = e.svc.Worktree(ctx, ids[0], "remove", a.Root, nil)
	wtErr(t, err, "swarm run")
	e.must(e.svc.StopSwarm(ctx, ids[0], r.ID))
	swmWaitRun(e, ids[0], r.ID, history.RunInterrupted)
}

// 2.2: сбой после резервирования, регистрации и копирования; занятый путь; подмена.
func TestWorktreeRecovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	id := e.create() // старый диалог без привязки к копии
	git := swmGit(e)
	e.write("imp.txt", "import me")
	v := viewTree(e, id, "status", "")
	v = viewTree(e, id, "create", v.Token, "imp.txt")
	if v.State != "ready" || wtRead(t, filepath.Join(v.Root, "imp.txt")) != "import me" {
		t.Fatal(v)
	}
	interrupt := func(keepGitDir bool) {
		tr := wtTree(e, id)
		tr.State = "preparing"
		if !keepGitDir {
			tr.GitDir = ""
		}
		wtSave(e, tr)
	}
	// После регистрации: каталог зарегистрирован, запись о нём не дошла.
	gitDir := wtTree(e, id).GitDir
	interrupt(false)
	if s := viewTree(e, id, "status", ""); s.State != "preparing" || s.Reason == "" {
		t.Fatal(s)
	}
	wtErr(t, e.svc.Send(ctx, id, "go"), "unavailable")
	if r := viewTree(e, id, "retry", ""); r.State != "ready" || wtTree(e, id).GitDir != gitDir {
		t.Fatal(r)
	}
	// После регистрации, до копирования правок.
	e.must(os.Remove(filepath.Join(v.Root, "imp.txt")))
	interrupt(true)
	if r := viewTree(e, id, "retry", ""); r.State != "ready" || wtRead(t, filepath.Join(v.Root, "imp.txt")) != "import me" {
		t.Fatal(r)
	}
	// После резервирования: ни каталога, ни ветки.
	interrupt(false)
	git("worktree", "unlock", v.Root)
	git("worktree", "remove", "--force", v.Root)
	git("branch", "-D", v.Branch)
	if r := viewTree(e, id, "retry", ""); r.State != "ready" || wtRead(t, filepath.Join(v.Root, "imp.txt")) != "import me" {
		t.Fatal(r)
	}
	// Ветка без каталога и чужой каталог по пути остаются как есть.
	interrupt(false)
	git("worktree", "unlock", v.Root)
	git("worktree", "remove", "--force", v.Root)
	_, err := e.svc.Worktree(ctx, id, "retry", "", nil)
	wtErr(t, err, "exists without the chat copy")
	git("rev-parse", "--verify", v.Branch)
	e.must(os.MkdirAll(v.Root, 0o755))
	wtGit(e, v.Root)("init", "-q")
	_, err = e.svc.Worktree(ctx, id, "retry", "", nil)
	wtErr(t, err, "occupied")
	if _, err := os.Stat(filepath.Join(v.Root, ".git")); err != nil {
		t.Fatal("чужой каталог тронут", err)
	}
	wtErr(t, e.svc.Send(ctx, id, "go"), "unavailable")
	_, err = e.svc.Worktree(ctx, id, "remove", v.Root, nil)
	wtErr(t, err, "occupied")
	e.must(os.Rename(v.Root, v.Root+".foreign"))
	viewTree(e, id, "remove", v.Root)
	git("rev-parse", "--verify", v.Branch)

	// Готовую копию подменили другим репозиторием: ход не идёт и в источник не уходит.
	other := e.create()
	w := viewTree(e, other, "status", "")
	if w.State != "ready" {
		t.Fatal(w)
	}
	wtGone(t, filepath.Join(w.Root, "imp.txt"))
	e.must(os.Rename(w.Root, w.Root+".moved"))
	e.must(os.MkdirAll(w.Root, 0o755))
	wtGit(e, w.Root)("init", "-q")
	if s := viewTree(e, other, "status", ""); s.State != "unavailable" || s.Reason == "" {
		t.Fatal(s)
	}
	wtErr(t, e.svc.Send(ctx, other, "go"), "")
	if e.read("a.go") != "package x\n" || len(e.open(other).Messages) != 0 {
		t.Fatal("исходная папка или история изменились")
	}
}

// 2.3: удаление отклоняется при занятости и пользовательских данных, ветка и история остаются.
func TestWorktreeRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g, _ := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	e.write(".gitignore", "*.log\n.fibe/\n")
	git := swmGit(e)
	id := e.create()
	v := viewTree(e, id, "status", "")
	g.set(swmHold)
	r := swmPropose(e, id, "hold")
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunRunning)
	_, err := e.svc.Worktree(ctx, id, "remove", v.Root, nil)
	wtErr(t, err, "swarm run")
	e.must(e.svc.StopSwarm(ctx, id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunInterrupted)

	tr := wtTree(e, id)
	tr.Pending = git("rev-parse", "HEAD^{tree}")
	wtSave(e, tr)
	_, err = e.svc.Worktree(ctx, id, "remove", v.Root, nil)
	wtErr(t, err, "interrupted")
	tr = wtTree(e, id)
	tr.Pending = ""
	wtSave(e, tr)

	_, err = e.svc.Worktree(ctx, id, "remove", "/elsewhere", nil)
	wtErr(t, err, "confirm removal")
	for _, name := range []string{"debug.log", "own.txt"} {
		wtWrite(t, filepath.Join(v.Root, name), "mine")
		_, err = e.svc.Worktree(ctx, id, "remove", v.Root, nil)
		wtErr(t, err, name)
		e.must(os.Remove(filepath.Join(v.Root, name)))
	}
	e.write("a.go", "package x // своё в источнике\n")
	wtWrite(t, filepath.Join(v.Root, "a.go"), "package x // правка копии\n")
	_, err = e.svc.Worktree(ctx, id, "remove", v.Root, nil)
	wtErr(t, err, "a.go")
	wtGit(e, v.Root)("checkout", "--", "a.go")

	// Служебные данные прогонов роя удалению не мешают.
	wtWrite(t, filepath.Join(v.Root, ".fibe", "runs", "t-1", "report.json"), "{}")
	if got := viewTree(e, id, "remove", v.Root); got.State != "removed" {
		t.Fatal(got)
	}
	wtGone(t, v.Root)
	git("rev-parse", "--verify", v.Branch)
	if s := viewTree(e, id, "status", ""); s.State != "removed" || len(e.open(id).Turns) != 0 {
		t.Fatal(s)
	}
	wtErr(t, e.svc.Send(ctx, id, "go"), "unavailable")
	if e.read("a.go") != "package x // своё в источнике\n" {
		t.Fatal("источник изменён")
	}
}

// 2.4: общая папка стала Git-проектом, повреждённый репозиторий, нет программы git.
func TestWorktreeFolderStates(t *testing.T) {
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("w1", "write_file", `{"path":"shared.txt","content":"shared"}`)), chtText("ok")))
	e, _, _ := wtEnv(t, st, nil)
	id := e.create()
	if v := viewTree(e, id, "status", ""); v.State != "shared" || v.Root != e.root {
		t.Fatal(v)
	}
	rvtTurn(e, id, 1, "write", 0)
	if e.read("shared.txt") != "shared" {
		t.Fatal("общая папка: файл не в ней")
	}
	swmGit(e)
	e.must(e.svc.SetDraft(ctx, id, "keep me"))
	wtErr(t, e.svc.Send(ctx, id, "next"), "choose a base")
	if s := e.open(id).Session; s.Draft != "keep me" || len(e.open(id).Turns) != 1 {
		t.Fatal(s)
	}
	if v := viewTree(e, id, "status", ""); v.State != "choose" {
		t.Fatal(v)
	}

	broken := t.TempDir()
	wtWrite(t, filepath.Join(broken, ".git"), "gitdir: /nonexistent/repository\n")
	x, err := e.svc.Create(ctx, broken)
	e.must(err)
	if v := viewTree(e, x.ID, "status", ""); v.State != "unavailable" || v.Reason == "" {
		t.Fatal(v)
	}
	wtErr(t, e.svc.Send(ctx, x.ID, "go"), "")
	if _, err := e.svc.Open(ctx, x.ID); err != nil {
		t.Fatal(err)
	}

	repo, err := filepath.EvalSymlinks(t.TempDir())
	e.must(err)
	g := wtGit(e, repo)
	g("init", "-q")
	wtWrite(t, filepath.Join(repo, "f"), "f")
	g("add", "f")
	g("commit", "-qm", "init")
	t.Setenv("PATH", t.TempDir())
	y, err := e.svc.Create(ctx, repo)
	e.must(err)
	wtErr(t, e.svc.Send(ctx, y.ID, "go"), "git is not installed")
	if v := viewTree(e, y.ID, "status", ""); v.State != "unavailable" || !strings.Contains(v.Reason, "git is not installed") {
		t.Fatal(v)
	}
}

// 3.1: инструкции, субагенты и инструменты — в копии; настройки — по ключу проекта.
func TestWorktreeExecutionRoot(t *testing.T) {
	t.Parallel()
	x := &agtExplorer{run: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{ResultText: "found"}, nil
	}}
	st := chtNewStand(t, chtSteps(
		chtCalls(agtExplore("e1", "look"), chtCall("w1", "write_file", `{"path":"note.txt","content":"n"}`)),
		chtText("ok"), chtText("ok2")))
	e, _, _ := wtEnv(t, st, agtUse(x))
	var mu sync.Mutex
	var asked []string
	e.load = func(repo string) (*config.Config, error) {
		mu.Lock()
		asked = append(asked, repo)
		mu.Unlock()
		return e.config(repo)
	}
	e.restart()
	e.write("AGENTS.md", "RULE-COMMITTED\n")
	swmGit(e)
	e.write("AGENTS.md", "RULE-LOCAL\n")
	id := e.create()
	v := viewTree(e, id, "status", "")
	v = viewTree(e, id, "create", v.Token)
	rvtTurn(e, id, 1, "look", 0)
	req := st.all()[0]
	if body := req.System + chtBody(req); !strings.Contains(body, "RULE-COMMITTED") || strings.Contains(body, "RULE-LOCAL") {
		t.Fatalf("правила не из копии: %s", body)
	}
	if len(x.asked) != 1 || x.asked[0].WorkDir != v.Root {
		t.Fatalf("субагент: %+v", x.asked)
	}
	if wtRead(t, filepath.Join(v.Root, "note.txt")) != "n" {
		t.Fatal("правка не в копии")
	}
	wtGone(t, e.path("note.txt"))
	// Смена модели: ход по-прежнему в копии.
	e.must(e.svc.SetModel(context.Background(), id, "other"))
	rvtTurn(e, id, 2, "again", 0)
	mu.Lock()
	defer mu.Unlock()
	for _, repo := range asked {
		if repo != e.root {
			t.Fatalf("настройки по пути копии: %v", asked)
		}
	}
}

// 3.1: codex получает каталог копии, его правки остаются в ней.
func TestWorktreeCodexRoot(t *testing.T) {
	t.Parallel()
	wt := filepath.Join(t.TempDir(), "worktrees")
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(
		codextest.Reply{Calls: []codextest.AppCall{cxCall("exec-1", "write_file", `{"path":"cx.txt","content":"codex"}`)}},
		codextest.Reply{Text: "Done"})}}, fakeScript{}, func(o *chat.Options) { o.WorktreeRoot = wt })
	swmGit(c.chtEnv)
	v := viewTree(c.chtEnv, c.id, "status", "")
	v = viewTree(c.chtEnv, c.id, "create", v.Token)
	c.must(c.svc.SetPermissions(context.Background(), c.id, chat.PermAllow))
	rvtTurn(c.chtEnv, c.id, 1, "write", 0)
	if wtRead(t, filepath.Join(v.Root, "cx.txt")) != "codex" {
		t.Fatal("правка codex не в копии")
	}
	wtGone(t, c.path("cx.txt"))
	starts := c.sent("thread/start")
	var p struct{ Cwd string }
	if len(starts) == 0 || json.Unmarshal(starts[0].Params, &p) != nil || p.Cwd != v.Root {
		t.Fatalf("каталог codex: %+v", starts)
	}
}

// 3.2: A и B одновременно меняют одноимённый файл в своих копиях; общая папка
// вне Git по-прежнему ждёт замка.
func TestWorktreeParallelDialogs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(_ int, r chtRequest) chtReply {
		last := r.last()
		switch {
		case strings.Contains(last, "alpha-go"):
			return chtCalls(chtCall("a1", "write_file", `{"path":"same.txt","content":"A"}`))
		case strings.Contains(last, "beta-go"):
			return chtCalls(chtCall("b1", "write_file", `{"path":"same.txt","content":"B"}`))
		}
		return chtText("done")
	})
	e, _, _ := wtEnv(t, st, nil)
	swmGit(e)
	a, b := e.create(), e.create()
	va, vb := viewTree(e, a, "status", ""), viewTree(e, b, "status", "")
	release, err := e.svc.HoldCopy(ctx, va.Root)
	e.must(err)
	e.send(a, "alpha-go")
	e.send(b, "beta-go")
	if got := e.ended(b, 1); got.State != history.TurnDone {
		t.Fatal(got)
	}
	if wtRead(t, filepath.Join(vb.Root, "same.txt")) != "B" {
		t.Fatal("B не записал свою копию")
	}
	wtGone(t, filepath.Join(va.Root, "same.txt"))
	release()
	if got := e.ended(a, 1); got.State != history.TurnDone || wtRead(t, filepath.Join(va.Root, "same.txt")) != "A" {
		t.Fatal(got)
	}
	wtGone(t, e.path("same.txt"))

	// Папка вне Git: ход ждёт замка общей копии.
	f, _, _ := wtEnv(t, st, nil)
	id := f.create()
	hold, err := f.svc.HoldCopy(ctx, f.root)
	f.must(err)
	f.send(id, "alpha-go")
	time.Sleep(300 * time.Millisecond)
	if _, err := os.Stat(f.path("same.txt")); !os.IsNotExist(err) {
		t.Fatal("ход общей папки не ждал замка")
	}
	hold()
	if got := f.ended(id, 1); got.State != history.TurnDone || f.read("same.txt") != "A" {
		t.Fatal(got)
	}
}

// 3.3: соседние чаты проекта видны, чужой проект и его прогон — нет.
func TestWorktreeSessionTools(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var other string
	var runID int64
	st := chtNewStand(t, func(i int, _ chtRequest) chtReply {
		if i == 0 {
			return chtCalls(chtCall("a", "list_sessions", "{}"), chtCall("b", "read_session", `{"session_id":"`+other+`"}`),
				chtCall("c", "swarm_status", `{"run_id":`+jsonInt(runID)+`}`), chtCall("d", "stop_swarm", `{"run_id":`+jsonInt(runID)+`}`))
		}
		return chtText("ok")
	})
	e, _, _ := wtEnv(t, st, nil)
	swmGit(e)
	a, b := e.create(), e.create()
	e.must(e.svc.SetTitle(ctx, b, "beta-chat"))
	x, err := e.svc.Create(ctx, t.TempDir())
	e.must(err)
	e.must(e.svc.SetTitle(ctx, x.ID, "gamma-chat"))
	other = x.ID
	r, err := e.store.AddRun(ctx, history.Run{SessionID: x.ID, Task: "gamma-run", Slider: "cheap"})
	e.must(err)
	runID = r.ID
	rvtTurn(e, a, 1, "look", 0)
	body := e.transcript(a)
	if !strings.Contains(body, "beta-chat") || strings.Contains(body, "gamma-") || strings.Count(body, "not found") < 3 {
		t.Fatal(body)
	}
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// 3.4: откат внутри копии, защита снимков прежнего поколения, перенесённое в источник не трогается.
func TestWorktreeRevertGeneration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("w1", "write_file", `{"path":"old.txt","content":"old"}`)), chtText("ok1"),
		chtCalls(chtCall("w2", "write_file", `{"path":"new.txt","content":"new"}`)), chtText("ok2")))
	e, _, wt := wtEnv(t, st, nil)
	dir := *wt
	*wt = ""
	e.restart()
	swmGit(e)
	id := e.create()
	rvtTurn(e, id, 1, "first", 0)
	*wt = dir
	e.restart()
	v := viewTree(e, id, "status", "")
	if v.State != "choose" || len(v.Paths) != 1 || v.Paths[0] != "old.txt" {
		t.Fatal(v)
	}
	v = viewTree(e, id, "create", v.Token)
	wtGone(t, filepath.Join(v.Root, "old.txt"))
	diffs, err := e.svc.ActionDiffs(ctx, id)
	e.must(err)
	if len(diffs) != 1 || len(diffs[0].Files) != 1 || diffs[0].Files[0].Path != "old.txt" {
		t.Fatal(diffs)
	}
	first := wtUser(e, id)[0].ID
	// Окно получает причину и предлагает откат только переписки.
	old, err := e.svc.PreviewRevert(ctx, id, first)
	e.must(err)
	if !strings.Contains(old.Unavailable, "previous worktree") || len(old.Files) != 0 {
		t.Fatalf("откат прежнего поколения: %+v", old)
	}

	rvtTurn(e, id, 2, "second", 0)
	p := viewTree(e, id, "preview", "")
	viewTree(e, id, "apply", p.Token)
	second := wtUser(e, id)[1].ID
	pre, err := e.svc.PreviewRevert(ctx, id, second)
	e.must(err)
	if len(pre.Files) != 1 || pre.Files[0].Path != "new.txt" {
		t.Fatalf("откат: %+v", pre.Files)
	}
	_, err = e.svc.Revert(ctx, id, second, history.RevertAll, pre.Files, nil)
	e.must(err)
	wtGone(t, filepath.Join(v.Root, "new.txt"))
	if e.read("new.txt") != "new" || e.read("old.txt") != "old" {
		t.Fatal("откат копии тронул источник")
	}
	_, err = e.svc.Unrevert(ctx, id, nil)
	e.must(err)
	if wtRead(t, filepath.Join(v.Root, "new.txt")) != "new" {
		t.Fatal("отмена отката")
	}
	// Откат только переписки до границы перехода доступен.
	_, err = e.svc.Revert(ctx, id, first, history.RevertDialog, nil, nil)
	e.must(err)
}

// 3.5: рой из модели получает корень и HEAD копии; прогон прежнего поколения не применяется.
func TestWorktreeSwarmGeneration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("wait"), chtText("next")))
	e, g, wt := wtEnv(t, st, nil)
	dir := *wt
	*wt = ""
	e.restart()
	git := swmGit(e)
	head := git("rev-parse", "HEAD")
	winner := func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		if err := swmBranch(spec.RepoRoot, spec.BaseRef, spec.TaskID, map[string][]byte{"a.go": []byte("package winner\n")}); err != nil {
			return nil, err
		}
		return swmReady(ctx, spec)
	}
	g.set(winner)
	id := e.create()
	old := swmPropose(e, id, "legacy")
	e.must(e.svc.ConfirmSwarm(ctx, id, old.ID))
	swmWaitRun(e, id, old.ID, history.RunFinished)
	*wt = dir
	e.restart()
	v := viewTree(e, id, "status", "")
	v = viewTree(e, id, "create", v.Token)
	_, err := e.svc.ApplySwarm(ctx, id, old.ID)
	wtErr(t, err, "previous worktree")
	if wtRead(t, filepath.Join(v.Root, "a.go")) != "package x\n" || e.read("a.go") != "package x\n" {
		t.Fatal("прогон прежнего поколения применён")
	}

	// У проекта с известным набором прогон из модели встаёт в очередь без карточки.
	e.send(id, "swarm it")
	e.ended(id, 1)
	runs := swmRuns(e, id)
	c := struct{ Run int64 }{runs[len(runs)-1].ID}
	if c.Run == old.ID || !runs[len(runs)-1].FromModel {
		t.Fatalf("прогон из модели: %+v", runs)
	}
	swmWaitRun(e, id, c.Run, history.RunFinished)
	e.ended(id, 2) // итог прогона из модели — следующий ход
	calls := g.calls()
	if got := calls[len(calls)-1]; got.RepoRoot != v.Root || got.BaseRef != head {
		t.Fatalf("рой из модели: %s %s", got.RepoRoot, got.BaseRef)
	}
	_, err = e.svc.ApplySwarm(ctx, id, c.Run)
	e.must(err)
	if wtRead(t, filepath.Join(v.Root, "a.go")) != "package winner\n" || e.read("a.go") != "package x\n" {
		t.Fatal("победитель не в копии")
	}
	if _, err := os.Stat(v.Root); err != nil {
		t.Fatal("рой убрал постоянную копию", err)
	}
}

// 4.1: просмотр видит коммиты копии, незакоммиченные и новые файлы.
func TestWorktreePreviewCommits(t *testing.T) {
	t.Parallel()
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	swmGit(e)
	id := e.create()
	v := viewTree(e, id, "status", "")
	cg := wtGit(e, v.Root)
	wtWrite(t, filepath.Join(v.Root, "a.go"), "package x // коммит\n")
	cg("commit", "-qam", "chat commit")
	wtWrite(t, filepath.Join(v.Root, "go.mod"), "module y\n")
	wtWrite(t, filepath.Join(v.Root, "fresh.txt"), "fresh")
	p := viewTree(e, id, "preview", "")
	if strings.Join(p.Paths, ",") != "a.go,fresh.txt,go.mod" || !strings.Contains(p.Diff, "коммит") || !strings.Contains(p.Diff, "module y") {
		t.Fatalf("%+v", p)
	}
}

// 4.2: смена ветки, сбой посреди записи с восстановлением, прерванный перенос.
func TestWorktreeTransferRecovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	wtWrite(t, e.path("z/keep"), "keep")
	git := swmGit(e)
	id := e.create()
	v := viewTree(e, id, "status", "")
	index := git("ls-files", "-s")

	// Смена ветки источника после просмотра.
	wtWrite(t, filepath.Join(v.Root, "a.go"), "package x // копия\n")
	p := viewTree(e, id, "preview", "")
	git("switch", "-q", "-c", "side")
	_, err := e.svc.Worktree(ctx, id, "apply", p.Token, nil)
	wtErr(t, err, "expired")
	git("switch", "-q", "-")

	// Сбой посреди записи: a.go записан, z/new.txt — нет; источник восстановлен.
	wtWrite(t, filepath.Join(v.Root, "z", "new.txt"), "new")
	e.must(os.Chmod(e.path("z"), 0o500))
	p = viewTree(e, id, "preview", "")
	_, err = e.svc.Worktree(ctx, id, "apply", p.Token, nil)
	e.must(os.Chmod(e.path("z"), 0o755))
	wtErr(t, err, "restored")
	if e.read("a.go") != "package x\n" || git("ls-files", "-s") != index {
		t.Fatal("источник не восстановлен")
	}
	wtGone(t, e.path("z/new.txt"))
	if s := viewTree(e, id, "status", ""); s.State != "ready" {
		t.Fatal(s)
	}
	p = viewTree(e, id, "preview", "")
	viewTree(e, id, "apply", p.Token)
	if e.read("a.go") != "package x // копия\n" || e.read("z/new.txt") != "new" || git("ls-files", "-s") != index {
		t.Fatal("повторный перенос")
	}
	if d := viewTree(e, id, "preview", ""); len(d.Paths) != 0 {
		t.Fatal("повторно показаны перенесённые правки", d.Paths)
	}

	// Прерванный перенос: дерево копии записано в журнал, источник в одном из состояний.
	wtWrite(t, filepath.Join(v.Root, "a.go"), "package x // второй раз\n")
	pending := func() string {
		idx := filepath.Join(t.TempDir(), "index")
		cg := wtGit(e, v.Root, "GIT_INDEX_FILE="+idx)
		cg("read-tree", "HEAD")
		cg("add", "-A")
		return cg("write-tree")
	}()
	interrupt := func() {
		tr := wtTree(e, id)
		tr.Pending = pending
		wtSave(e, tr)
	}
	// Записи не было: откат без изменений.
	interrupt()
	if s := viewTree(e, id, "status", ""); s.State != "interrupted" {
		t.Fatal(s)
	}
	wtErr(t, e.svc.Send(ctx, id, "go"), "unavailable")
	if r := viewTree(e, id, "retry", ""); r.State != "ready" || !strings.Contains(r.Reason, "undone") || e.read("a.go") != "package x // копия\n" {
		t.Fatal(r)
	}
	// Запись дошла, журнал не снят: перенос считается завершённым.
	interrupt()
	e.write("a.go", "package x // второй раз\n")
	if r := viewTree(e, id, "retry", ""); r.State != "ready" || r.Reason != "" {
		t.Fatal(r)
	}
	if d := viewTree(e, id, "preview", ""); len(d.Paths) != 0 {
		t.Fatal("журнал не учёл завершённый перенос", d.Paths)
	}
	// Третья версия: обе сохраняются, повтор заблокирован.
	wtWrite(t, filepath.Join(v.Root, "a.go"), "package x // третий\n")
	pending = func() string {
		idx := filepath.Join(t.TempDir(), "index")
		cg := wtGit(e, v.Root, "GIT_INDEX_FILE="+idx)
		cg("read-tree", "HEAD")
		cg("add", "-A")
		return cg("write-tree")
	}()
	interrupt()
	e.write("a.go", "package x // чужое\n")
	_, err = e.svc.Worktree(ctx, id, "retry", "", nil)
	wtErr(t, err, "changed outside the transfer")
	if e.read("a.go") != "package x // чужое\n" || wtRead(t, filepath.Join(v.Root, "a.go")) != "package x // третий\n" {
		t.Fatal("версии не сохранены")
	}
	if s := viewTree(e, id, "status", ""); s.State != "interrupted" {
		t.Fatal(s)
	}
}
