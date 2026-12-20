package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/skills"
)

func chtOK(int, chtRequest) chtReply { return chtText("ок") }

// chtBlocks — тексты блоков последнего сообщения запроса.
func chtBlocks(r chtRequest) []string {
	var out []string
	for _, b := range r.Messages[len(r.Messages)-1].Content {
		var x struct{ Text string }
		_ = json.Unmarshal(b, &x)
		out = append(out, x.Text)
	}
	return out
}

// Сценарий «Упоминание файла».
func TestChatMentionAttachesFile(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := chtNew(t, st, nil)
	e.must(os.MkdirAll(e.path("internal/x"), 0o700))
	e.write("internal/x/a.go", "package x\n")
	e.write("с пробелом.txt", "пробел\n")
	e.write("b.", "точка\n")
	id := e.create()
	n := 0
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"посмотри @internal/x/a.go", []string{"<file path=\"internal/x/a.go\">\npackage x\n</file>"}},
		{"@internal/x/a.go: это (@internal/x/a.go), и ещё «@./internal/x/a.go»!", []string{"<file path=\"internal/x/a.go\">\npackage x\n</file>"}},
		{`вот @"с пробелом.txt" и @b.`, []string{"<file path=\"с пробелом.txt\">\nпробел\n</file>", "<file path=\"b.\">\nточка\n</file>"}},
		{"почта u@internal/x/a.go, @internal/x, @internal, @missing.go, @../" + filepath.Base(e.root) + "/internal/x/a.go @" + e.root + "/internal/x/a.go @", nil},
	} {
		e.send(id, tc.text)
		n++
		e.ended(id, n)
		got := chtBlocks(st.all()[n-1])
		if got[0] != tc.text || strings.Join(got[1:], "|") != strings.Join(tc.want, "|") {
			t.Errorf("%s:\n%q\nнужно %q", tc.text, got, tc.want)
		}
	}
	// Название — слова пользователя, а не содержимое файла.
	if got := e.open(id).Session.Title; got != "посмотри @internal/x/a.go" {
		t.Errorf("название: %q", got)
	}
}

// Сценарий «Упоминание секрета» и другие файлы, которые читать нельзя.
func TestChatMentionRefused(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	st := chtNewStand(t, func(int, chtRequest) chtReply { r := chtText("ок"); r.hold = hold; return r })
	e := chtNew(t, st, nil)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	e.must(os.WriteFile(outside, []byte("СНАРУЖИ"), 0o600))
	e.must(os.Symlink(outside, e.path("link.txt")))
	e.write(".env", "TOKEN=1")
	e.must(os.Symlink(".env", e.path("alias.txt")))
	e.write("bin", "a\x00b")
	id := e.create()
	refused := func() {
		t.Helper()
		for mention, reason := range map[string]string{
			"@.env": "secret", "@alias.txt": "secret", "@link.txt": "outside", "@bin": "binary"} {
			err := e.svc.Send(context.Background(), id, "смотри "+mention)
			if err == nil || !strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), strings.TrimPrefix(mention, "@")) {
				t.Errorf("%s: %v", mention, err)
			}
		}
	}
	refused()
	if state := e.open(id); len(state.Turns) != 0 || len(st.all()) != 0 {
		t.Fatalf("после отказа: %+v", state)
	}
	e.send(id, "привет")
	refused()
	if q := e.open(id).Queue; len(q) != 0 {
		t.Errorf("негодное сообщение в очереди: %+v", q)
	}
	close(hold)
	e.ended(id, 1)
}

// Файл из очереди читается в момент отправки.
func TestChatMentionReadWhenSent(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	st := chtNewStand(t, func(n int, _ chtRequest) chtReply {
		r := chtText("ок")
		if n == 0 {
			r.hold = hold
		}
		return r
	})
	e := chtNew(t, st, nil)
	e.write("a.txt", "старое")
	e.write("b.txt", "обычный")
	id := e.create()
	e.send(id, "раз")
	e.send(id, "смотри @a.txt")
	e.send(id, "и @b.txt")
	e.write("a.txt", "новое")
	e.write("b.txt", "дво\x00ичный")
	close(hold)
	e.ended(id, 2)
	got := strings.Join(chtBlocks(st.all()[1]), "|")
	chtContains(t, "запрос", got, "новое", "и @b.txt")
	if strings.Contains(got, "ичный") {
		t.Errorf("двоичный файл ушёл модели: %q", got)
	}
	ev := e.wait(id, 1, "предупреждение", func(ev chat.Event) bool { return ev.Kind == chat.EventNotice })
	chtContains(t, "предупреждение", ev.Notice, "b.txt", "binary")
}

func chtSkill(t *testing.T, root, name, front, body string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	text := "---\nname: " + name + "\ndescription: про " + name + "\n" + front + "---\n" + body
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestChatSkills(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(n int, _ chtRequest) chtReply {
		if n == 4 {
			return chtCalls(chtCall("t1", "invoke_skill", `{"name":"plain"}`), chtCall("t2", "invoke_skill", `{"name":"none"}`),
				chtCall("t3", "invoke_skill", `{"name":"lint"}`))
		}
		return chtText("ок")
	})
	e := chtNew(t, st, func(o *chat.Options) {
		o.SkillRoots = func(repo string) []skills.Root {
			return []skills.Root{{Label: "claude", Dir: filepath.Join(repo, ".claude", "skills")}}
		}
	})
	root := e.path(".claude/skills")
	chtSkill(t, root, "plain", "", "ТЕЛО-PLAIN")
	chtSkill(t, root, "lint", "triggers: [линтер]\n", "ТЕЛО-LINT !`echo ВЗЛОМ`")
	id := e.create()
	e.send(id, "/plain сделай")
	e.ended(id, 1)
	first := st.all()[0]
	if got := chtBlocks(first); len(got) != 2 || got[0] != "/plain сделай" || !strings.Contains(got[1], "ТЕЛО-PLAIN") || strings.Contains(got[1], "ТЕЛО-LINT") {
		t.Errorf("явный скилл: %q", got)
	}
	chtContains(t, "промпт", first.System, "- lint: про lint", "- plain: про plain")
	if n := len(first.Tools); first.Tools[n-4].Name != "invoke_skill" || first.Tools[n-3].Name != "explore" || first.Tools[n-2].Name != "web_fetch" || first.Tools[n-1].Name != "ask_user" {
		t.Errorf("инструменты: %+v", first.Tools)
	}
	e.send(id, "запусти линтер")
	e.ended(id, 2)
	got := strings.Join(chtBlocks(st.all()[1]), "|")
	chtContains(t, "скилл по триггеру", got, "ТЕЛО-LINT", skills.ShellStub)
	if strings.Contains(got, "ВЗЛОМ") {
		t.Errorf("шелл-вставка исполнена: %s", got)
	}
	e.wait(id, 1, "предупреждение", func(ev chat.Event) bool { return ev.Kind == chat.EventNotice && strings.Contains(ev.Notice, "lint") })
	// Второй раз по триггеру — не внедряется, явно — внедряется; незнакомое имя — текст.
	e.send(id, "ещё раз линтер")
	e.ended(id, 3)
	e.send(id, "/lint снова")
	e.ended(id, 4)
	reqs := st.all()
	if n := len(chtBlocks(reqs[2])); n != 1 {
		t.Errorf("повтор по триггеру: %d блоков", n)
	}
	if n := len(chtBlocks(reqs[3])); n != 2 {
		t.Errorf("явный повтор: %d блоков", n)
	}
	e.must(e.svc.SetMode(ctx, id, chat.ModePlan))
	e.send(id, "/usr/bin странный путь")
	e.ended(id, 5)
	reqs = st.all()
	if n := len(chtBlocks(reqs[4])); n != 1 {
		t.Errorf("незнакомое имя: %d блоков", n)
	}
	results := reqs[5].last()
	chtContains(t, "invoke_skill в режиме Plan", results, "ТЕЛО-PLAIN", "ТЕЛО-LINT", skills.ShellStub, `"is_error":true`)
	if strings.Count(results, `"is_error":true`) != 1 {
		t.Errorf("результаты: %s", results)
	}
}

func TestChatRepositoryRules(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "раз")
	e.ended(id, 1)
	e.write("AGENTS.md", "Пиши тесты первыми.")
	e.send(id, "два")
	e.ended(id, 2)
	e.write("AGENTS.md", strings.Repeat("я", 40<<10)+"КОНЕЦ")
	e.send(id, "три")
	e.ended(id, 3)
	outside := filepath.Join(t.TempDir(), "x.md")
	e.must(os.WriteFile(outside, []byte("СНАРУЖИ"), 0o600))
	e.must(os.Remove(e.path("AGENTS.md")))
	e.must(os.Symlink(outside, e.path("AGENTS.md")))
	e.send(id, "четыре")
	if got := e.ended(id, 4); got.State != history.TurnDone {
		t.Errorf("ход со ссылкой наружу: %+v", got)
	}
	reqs := st.all()
	if strings.Contains(reqs[0].System, "AGENTS.md") || strings.Contains(reqs[3].System, "СНАРУЖИ") {
		t.Error("инструкций быть не должно")
	}
	chtContains(t, "промпт", reqs[1].System, "AGENTS.md", "Пиши тесты первыми.")
	if s := reqs[2].System; strings.Contains(s, "КОНЕЦ") || !strings.Contains(s, "is cut") || strings.ContainsRune(s, '\uFFFD') || len(s) > 70<<10 {
		t.Errorf("длинный AGENTS.md: %d байт", len(s))
	}
}

// Сценарий «Чужой адрес модели»: ни одного запроса, даже за списком моделей.
func TestChatUntrustedRepository(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(_ int, r chtRequest) chtReply {
		if strings.Contains(r.last(), "спроси") {
			return chtCalls(chtCall("q", "ask_user", `{"questions":[{"question":"Как?","kind":"text"}]}`))
		}
		return chtText("ок")
	})
	e := chtNew(t, st, nil)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", e.root, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	e.must(os.MkdirAll(e.path(".fibe"), 0o700))
	e.write(".fibe/profiles.yaml", "default_local: local\nprofiles:\n  local:\n    kind: local_stand\n    family: qwen\n    base_url: "+st.url+"\n    model: qwen-test\n")
	global := t.TempDir()
	e.load = func(repo string) (*config.Config, error) { return config.Load(global, repo) }
	e.restart()
	id, waiting := e.create(), e.create()
	// Свой, не закоммиченный конфиг — можно.
	e.send(id, "привет")
	e.ended(id, 1)
	e.send(waiting, "спроси")
	card := e.card(waiting, 1)
	git("add", "-A")
	git("commit", "-qm", "init")
	st.mu.Lock()
	before := len(st.requests) + st.asked
	st.mu.Unlock()
	for name, err := range map[string]error{
		"Send":       e.svc.Send(ctx, id, "ещё"),
		"Send image": e.svc.Send(ctx, id, "ещё", chat.ImageInput{Name: "a.png", Data: imgPNG(t, 1)}),
		"Compact":    e.svc.Compact(ctx, id),
		"Answer":     e.svc.Answer(ctx, waiting, card.ID, []chat.Answer{{Text: "так"}}),
	} {
		if err == nil || !strings.Contains(err.Error(), "base_url") || !strings.Contains(err.Error(), "~/.config/fibe") {
			t.Errorf("%s: %v", name, err)
		}
	}
	state := e.open(id)
	if len(state.Turns) != 1 || len(state.Messages) != 2 || len(e.open(waiting).Pending) != 1 {
		t.Errorf("после отказа: %+v", state)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if after := len(st.requests) + st.asked; after != before {
		t.Errorf("ушло запросов: %d", after-before)
	}
}

// Очередь, которую не удалось отправить, остаётся, а причина видна.
func TestChatQueueSendFailureIsShown(t *testing.T) {
	t.Parallel()
	hold := make(chan struct{})
	e := chtNew(t, chtNewStand(t, func(int, chtRequest) chtReply { r := chtText("ок"); r.hold = hold; return r }), nil)
	id := e.create()
	e.send(id, "раз")
	e.send(id, "два")
	e.must(e.svc.SetModel(context.Background(), id, "missing"))
	close(hold)
	ev := e.wait(id, 1, "причина", func(ev chat.Event) bool { return ev.Kind == chat.EventNotice })
	chtContains(t, "причина", ev.Notice, "missing")
	if state := e.open(id); len(state.Queue) != 1 || len(state.Turns) != 1 {
		t.Errorf("очередь: %+v, ходов %d", state.Queue, len(state.Turns))
	}
}
