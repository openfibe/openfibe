package chat_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Сценарии chat-sessions «Режим разрешений», «Новый режим разрешений и его
// смена», «Что режим разрешений не меняет», «Разрешить всё», «Отказывать без
// вопроса», «Команды в песочнице» (chat-permissions). Хелперы — с префиксом prm.

// prmBox — песочница теста: настоящий контейнер с подменным рантаймом.
type prmBox struct {
	mu    sync.Mutex
	on    bool       // раздел sandbox в общем конфиге
	calls [][]string // аргументы рантайма
}

func (b *prmBox) runs() [][]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.calls)
}

func (b *prmBox) set(on bool) {
	b.mu.Lock()
	b.on = on
	b.mu.Unlock()
}

// options — конфиг с разделом sandbox, пока on, и песочница с подменным рантаймом.
func (b *prmBox) options(t *testing.T, more ...func(*chat.Options)) func(*chat.Options) {
	cache := filepath.Join(t.TempDir(), "sandbox", "gocache")
	return func(o *chat.Options) {
		base := o.Config
		o.Config = func(repo string) (*config.Config, error) {
			cfg, err := base(repo)
			b.mu.Lock()
			if b.on && cfg != nil {
				cfg.Sandbox = config.SandboxConfig{Image: "box:1"}
			}
			b.mu.Unlock()
			return cfg, err
		}
		o.Sandbox = func(_ context.Context, cfg *config.Config) (sandbox.Env, error) {
			return sandbox.NewContainer(sandbox.Options{Image: cfg.Sandbox.Image, BuildCache: cache,
				Exec: func(_ context.Context, _ string, args ...string) (proc.Result, error) {
					b.mu.Lock()
					b.calls = append(b.calls, slices.Clone(args))
					b.mu.Unlock()
					return proc.Result{Stdout: []byte("in container\n")}, nil
				}})
		}
		for _, f := range more {
			f(o)
		}
	}
}

func prmResult(t *testing.T, st *chtStand, id string) (string, bool) {
	t.Helper()
	all := st.all()
	return wfResult(t, all[len(all)-1], id)
}

// «Разрешить всё»: команда, секрет и .fibe без карточки; инструмент записи
// в .fibe отказывает; адрес без источника читается, адрес машины — нет.
func TestChatPermAllowAll(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	site := wfNewSite(t)
	st := chtNewStand(t, chtSteps(
		chtCalls(chtTerminal("t1", "echo one >> log"), chtTerminal("t2", "cat .env; echo done"),
			chtTerminal("t3", "mkdir -p .fibe && echo x > .fibe/y"),
			chtCall("w1", "write_file", `{"path":".fibe/z","content":"z"}`),
			wfCall("f1", site.url+"/?k=AKIA"), wfCall("f2", "http://10.0.0.1:9/")),
		chtText("готово"),
	))
	e := chtNew(t, st, wfOptions)
	e.write(".env", "KEY=1\n")
	id := e.create()
	e.must(e.svc.SetPermissions(ctx, id, chat.PermAllow))
	if got := e.open(id).Session.Permissions; got != chat.PermAllow {
		t.Fatalf("режим: %q", got)
	}
	e.send(id, "работай")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	wfNoCards(t, e, id)
	if got := e.read("log"); got != "one\n" {
		t.Errorf("команда: %q", got)
	}
	if out, isErr := prmResult(t, st, "t2"); isErr || !strings.Contains(out, "KEY=1") {
		t.Errorf("команда с .env: %v %q", isErr, out)
	}
	if got := e.read(".fibe/y"); got != "x\n" {
		t.Errorf("команда в .fibe: %q", got)
	}
	if out, isErr := prmResult(t, st, "w1"); !isErr || !strings.Contains(out, ".fibe") {
		t.Errorf("write_file в .fibe: %v %q", isErr, out)
	}
	if site.count("/") != 1 {
		t.Errorf("чтения: %v", site.hits)
	}
	if out, isErr := prmResult(t, st, "f2"); !isErr || !strings.Contains(out, "local network") {
		t.Errorf("адрес машины: %v %q", isErr, out)
	}
}

// «Отказывать без вопроса», «Разрешённое раньше», «Смена режима при открытой
// карточке»: карточка, открытая до смены, ждёт ответа; «всегда» действует.
func TestChatPermDeny(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	site := wfNewSite(t)
	st := chtNewStand(t, chtSteps(
		chtCalls(chtTerminal("t1", "echo one >> log")),
		chtCalls(chtTerminal("t2", "echo one >> log"), chtTerminal("t3", "echo two >> log"), wfCall("f1", site.url+"/?k=AKIA")),
		chtText("понял"),
	))
	e := chtNew(t, st, wfOptions)
	id := e.create()
	e.send(id, "работай")
	p := e.card(id, 1)
	e.must(e.svc.SetPermissions(ctx, id, chat.PermDeny))
	if n := len(e.open(id).Pending); n != 1 {
		t.Fatalf("карточка после смены режима: %d", n)
	}
	e.must(e.svc.Decide(ctx, id, p.ID, chat.Decision{Allow: true, Always: true}))
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	if got := e.read("log"); got != "one\none\n" {
		t.Errorf("исполнено: %q", got)
	}
	if out, isErr := prmResult(t, st, "t3"); !isErr || !strings.Contains(out, "Deny") || strings.Contains(out, "the user rejected") {
		t.Errorf("отказ команды: %v %q", isErr, out)
	}
	if out, isErr := prmResult(t, st, "f1"); !isErr || !strings.Contains(out, "Deny") {
		t.Errorf("отказ адреса: %v %q", isErr, out)
	}
	if site.count("/") != 0 {
		t.Errorf("чтения: %v", site.hits)
	}
	if n := len(e.open(id).Pending); n != 0 {
		t.Errorf("открытых карточек: %d", n)
	}
	e.mu.Lock()
	cards := 0
	for _, ev := range e.events {
		if ev.SessionID == id && ev.Kind == chat.EventPending {
			cards++
		}
	}
	e.mu.Unlock()
	if cards != 1 {
		t.Errorf("карточек %d, нужна одна — до смены режима", cards)
	}
}

// «Режим разрешений»: неизвестное значение отклоняется, режим переживает
// перезапуск и переходит в ответвление; новый диалог берёт режим из настроек,
// «Умолчание Sandbox без песочницы» — Ask.
func TestChatPermStoredAndDefault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := &config.AppSettings{NewChatPermissions: "deny"}
	box := &prmBox{}
	st := chtNewStand(t, chtSteps(chtText("ок")))
	e := chtNew(t, st, box.options(t, appSettings(s)))
	id := e.create()
	if got := e.open(id).Session.Permissions; got != chat.PermDeny {
		t.Fatalf("новый диалог: %q", got)
	}
	if err := e.svc.SetPermissions(ctx, id, "yolo"); err == nil || !strings.Contains(err.Error(), "allowed: ask, allow, deny, sandbox") {
		t.Errorf("неизвестный режим: %v", err)
	}
	e.send(id, "привет")
	e.ended(id, 1)
	e.restart()
	if got := e.open(id).Session.Permissions; got != chat.PermDeny {
		t.Errorf("после перезапуска: %q", got)
	}
	msgs := e.open(id).Messages
	f, err := e.svc.Fork(ctx, id, msgs[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if f.Permissions != chat.PermDeny {
		t.Errorf("ответвление: %q", f.Permissions)
	}
	s.NewChatPermissions = "sandbox"
	if got := e.open(e.create()).Session.Permissions; got != chat.PermAsk {
		t.Errorf("sandbox без раздела: %q", got)
	}
	box.set(true)
	x := e.create()
	if got := e.open(x); got.Session.Permissions != chat.PermSandbox || !got.SandboxReady {
		t.Errorf("sandbox с разделом: %q %v", got.Session.Permissions, got.SandboxReady)
	}
}

// «Команды в песочнице»: команда не из списка и git — в контейнере только на
// чтение с закрытым .env, без карточки; команда из списка — на машине;
// «Раздел sandbox пропал» и «Без раздела sandbox».
func TestChatPermSandbox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	box := &prmBox{}
	st := chtNewStand(t, chtSteps(
		chtCalls(chtTerminal("t1", "make check"), chtTerminal("t2", "git commit -qm x"), chtTerminal("t3", "ls")),
		chtText("готово"),
		chtCalls(chtTerminal("t4", "make check")),
		chtText("понял"),
	))
	e := chtNew(t, st, box.options(t))
	e.write(".env", "KEY=1\n")
	e.write("a.txt", "a")
	id := e.create()
	if err := e.svc.SetPermissions(ctx, id, chat.PermSandbox); err == nil || !strings.Contains(err.Error(), "sandbox section") {
		t.Fatalf("без раздела: %v", err)
	}
	if got := e.open(id); got.Session.Permissions != chat.PermAsk || got.SandboxReady {
		t.Fatalf("режим после отказа: %q %v", got.Session.Permissions, got.SandboxReady)
	}
	box.set(true)
	e.must(e.svc.SetPermissions(ctx, id, chat.PermSandbox))
	e.send(id, "проверь")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	t1, _ := prmResult(t, st, "t1")
	t3, t3Err := prmResult(t, st, "t3")
	box.set(false) // раздел убрали, пока диалог в Sandbox
	e.send(id, "ещё")
	if turn := e.ended(id, 2); turn.State != history.TurnDone {
		t.Fatalf("второй ход: %+v", turn)
	}
	wfNoCards(t, e, id)
	runs := box.runs()
	if len(runs) != 2 {
		t.Fatalf("запусков контейнера %d: %v", len(runs), runs)
	}
	for i, want := range []string{"make check", "git commit -qm x"} {
		args := runs[i]
		if !slices.Contains(args, e.root+":"+e.root+":ro") || !slices.Contains(args, "none") ||
			!slices.ContainsFunc(args, func(v string) bool { return strings.HasSuffix(v, ":"+e.path(".env")+":ro") }) ||
			args[len(args)-1] != want {
			t.Errorf("запуск %d: %v", i, args)
		}
	}
	if !strings.Contains(t1, "in container") {
		t.Errorf("вывод песочницы: %q", t1)
	}
	if t3Err || !strings.Contains(t3, "a.txt") {
		t.Errorf("команда из списка: %v %q", t3Err, t3)
	}
	if out, isErr := prmResult(t, st, "t4"); !isErr || !strings.Contains(out, "sandbox") {
		t.Errorf("раздел пропал: %v %q", isErr, out)
	}
	if _, err := os.Stat(e.path(".env")); err != nil {
		t.Errorf(".env: %v", err)
	}
}

// При известном наборе во всех режимах ход продолжается сразу.
func TestChatPermAutoStartSwarm(t *testing.T) {
	t.Parallel()
	for _, perm := range []string{chat.PermAsk, chat.PermAllow, chat.PermDeny, chat.PermSandbox} {
		t.Run(perm, func(t *testing.T) {
			st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("жду")))
			box := &prmBox{on: true}
			e := chtNew(t, st, box.options(t, func(o *chat.Options) { o.Swarm = &swmEngine{} }))
			git := swmGit(e)
			id := e.create()
			e.must(e.svc.SetPermissions(context.Background(), id, perm))
			e.must(e.svc.SetSlider(context.Background(), id, config.ModeCheap))
			r := swmAutoRun(e, id, 1)
			wfNoCards(t, e, id)
			if r.Slider != config.ModeCheap || r.Base != git("rev-parse", "HEAD") {
				t.Fatalf("прогон: %+v", r)
			}
			chtContains(t, "ответ", st.all()[1].last(), "s1", "queued", "cheap", r.Base[:12])
			swmWaitRun(e, id, r.ID, history.RunRunning)
		})
	}
}

func TestChatPermKeepsLimits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	st2 := chtNewStand(t, chtSteps(chtCalls(chtTerminal("t1", "rm -f keep.txt")), chtText("нельзя")))
	e2 := chtNew(t, st2, nil)
	e2.write("keep.txt", "x")
	id2 := e2.create()
	e2.must(e2.svc.SetMode(ctx, id2, chat.ModePlan))
	e2.must(e2.svc.SetPermissions(ctx, id2, chat.PermAllow))
	e2.send(id2, "почисти")
	e2.ended(id2, 1)
	wfNoCards(t, e2, id2)
	if out, isErr := prmResult(t, st2, "t1"); !isErr {
		t.Errorf("rm в Plan: %q", out)
	}
	if got := e2.read("keep.txt"); got != "x" {
		t.Errorf("keep.txt: %q", got)
	}
}

// Проект перенесли, на старом месте — ссылка: секреты ищутся в настоящем
// каталоге, заглушки ложатся туда, где смонтирована копия.
func TestChatPermSandboxMovedRepo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	box := &prmBox{on: true}
	st := chtNewStand(t, chtSteps(chtCalls(chtTerminal("t1", "make check")), chtText("готово")))
	e := chtNew(t, st, box.options(t))
	e.must(os.MkdirAll(e.path("sub"), 0o700))
	e.write("sub/.env", "KEY=1\n")
	id := e.create()
	e.must(e.svc.SetPermissions(ctx, id, chat.PermSandbox))
	moved := e.root + "-moved"
	if err := os.Rename(e.root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, e.root); err != nil {
		t.Fatal(err)
	}
	e.send(id, "проверь")
	e.ended(id, 1)
	runs := box.runs()
	if len(runs) != 1 {
		out, _ := prmResult(t, st, "t1")
		t.Fatalf("запусков контейнера %d: %q", len(runs), out)
	}
	secret := filepath.Join(moved, "sub", ".env")
	if !slices.Contains(runs[0], moved+":"+moved+":ro") ||
		!slices.ContainsFunc(runs[0], func(v string) bool { return strings.HasSuffix(v, ":"+secret+":ro") }) {
		t.Errorf("запуск: %v", runs[0])
	}
}

// Каталог копии не прочитать — секреты не найти: отказ без контейнера.
func TestChatPermSandboxUnreadable(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root читает любой каталог")
	}
	ctx := context.Background()
	box := &prmBox{on: true}
	st := chtNewStand(t, chtSteps(chtCalls(chtTerminal("t1", "make check")), chtText("готово")))
	e := chtNew(t, st, box.options(t))
	e.must(os.MkdirAll(e.path("locked"), 0o700))
	e.write("locked/.env", "KEY=1\n")
	if err := os.Chmod(e.path("locked"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(e.path("locked"), 0o700) })
	id := e.create()
	e.must(e.svc.SetPermissions(ctx, id, chat.PermSandbox))
	e.send(id, "проверь")
	e.ended(id, 1)
	wfNoCards(t, e, id)
	if out, isErr := prmResult(t, st, "t1"); !isErr || !strings.Contains(out, "secret") {
		t.Errorf("результат: %v %q", isErr, out)
	}
	if n := len(box.runs()); n != 0 {
		t.Errorf("контейнер запущен %d раз", n)
	}
}

// В режиме Sandbox адрес без источника спрашивает, как в Ask.
func TestChatPermSandboxFetchAsks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	site := wfNewSite(t)
	box := &prmBox{on: true}
	st := chtNewStand(t, chtSteps(chtCalls(wfCall("f1", site.url+"/?k=AKIA")), chtText("жду")))
	e := chtNew(t, st, func(o *chat.Options) { wfOptions(o); box.options(t)(o) })
	id := e.create()
	e.must(e.svc.SetPermissions(ctx, id, chat.PermSandbox))
	e.send(id, "прочитай")
	wfFetchCard(t, e.card(id, 1))
	if site.count("/") != 0 {
		t.Errorf("чтения без согласия: %v", site.hits)
	}
	e.must(e.svc.Stop(ctx, id))
}
