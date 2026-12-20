package chat_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
)

// add-gui 5.4: изменения рабочей копии и диалога (спека «Просмотр изменений»).

func chgGit(e *chtEnv, dir string) func(args ...string) string {
	return func(args ...string) string {
		e.t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			e.t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
}

func chgPaths(c chat.Changes) []string {
	var out []string
	for _, f := range c.Files {
		out = append(out, f.Path)
	}
	return out
}

func chgFile(t *testing.T, c chat.Changes, path string) chat.FileDiff {
	t.Helper()
	for _, f := range c.Files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("нет файла %s в %v", path, chgPaths(c))
	return chat.FileDiff{}
}

// Сценарий «Изменения диалога»: вид диалога — только его файлы, рабочая копия — все.
func TestSessionChanges(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtCalls(dfsEdit("e1", "a.go", "a0", "a1"), dfsWrite("w1", "c.go", "new\n")), chtText("готово"))
	git := chgGit(e, e.root)
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "init")
	rvtTurn(e, id, 1, "поправь", 0)
	e.write("b.go", "b1") // правка пользователя
	e.write("u.txt", "mine\n")
	ctx := context.Background()

	mine, err := e.svc.SessionChanges(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got := chgPaths(mine); !slices.Equal(got, []string{"a.go", "c.go"}) || mine.Unavailable != "" {
		t.Fatalf("диалог: %v %q", got, mine.Unavailable)
	}
	a := chgFile(t, mine, "a.go")
	if a.Added != 1 || a.Removed != 1 || !strings.Contains(a.Patch, "-a0") || !strings.Contains(a.Patch, "+a1") {
		t.Errorf("a.go: %+v", a)
	}

	all, err := e.svc.WorkingChanges(ctx, e.root)
	if err != nil {
		t.Fatal(err)
	}
	if got := chgPaths(all); !slices.Equal(got, []string{"a.go", "b.go", "c.go", "u.txt"}) || all.Unavailable != "" {
		t.Fatalf("рабочая копия: %v %q", got, all.Unavailable)
	}
	b := chgFile(t, all, "b.go")
	if !strings.Contains(b.Patch, "-b0") || !strings.Contains(b.Patch, "+b1") {
		t.Errorf("b.go: %q", b.Patch)
	}
	u := chgFile(t, all, "u.txt")
	if u.Added != 1 || u.Removed != 0 || !strings.Contains(u.Patch, "+mine") || !strings.Contains(u.Patch, "new file") {
		t.Errorf("новый файл: %+v", u)
	}
}

// Файл, который диалог изменил, а пользователь вернул как было, в вид диалога не входит.
func TestSessionChangesNetZero(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtCalls(dfsEdit("e1", "a.go", "a0", "a1")), chtText("готово"))
	rvtTurn(e, id, 1, "поправь", 0)
	e.write("a.go", "a0")
	got, err := e.svc.SessionChanges(context.Background(), id)
	if err != nil || len(got.Files) != 0 || got.Unavailable != "" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestSessionChangesNoActions(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtText("привет"))
	rvtTurn(e, id, 1, "привет", 0)
	got, err := e.svc.SessionChanges(context.Background(), id)
	if err != nil || len(got.Files) != 0 || got.Unavailable != "" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := e.svc.SessionChanges(context.Background(), "nope"); err == nil {
		t.Fatal("нет ошибки для неизвестного диалога")
	}
}

// Снимки убраны — вид диалога называет причину, а не молчит.
func TestSessionChangesSnapshotsGone(t *testing.T) {
	t.Parallel()
	var snaps string
	e := chtNew(t, chtNewStand(t, chtSteps(chtCalls(dfsEdit("e1", "a.go", "a0", "a1")), chtText("готово"))), func(o *chat.Options) {
		snaps = o.SnapshotRoot
	})
	e.write("a.go", "a0")
	id := e.create()
	rvtTurn(e, id, 1, "поправь", 0)
	if snaps == "" {
		t.Skip("корень снимков не задан в окружении теста")
	}
	if err := os.RemoveAll(snaps); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.SessionChanges(context.Background(), id)
	if err != nil || got.Unavailable == "" || len(got.Files) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestWorkingChangesNotRepo(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	e.write("a.go", "x")
	got, err := e.svc.WorkingChanges(context.Background(), e.root)
	if err != nil || got.Unavailable == "" || len(got.Files) != 0 {
		t.Fatalf("%+v %v", got, err)
	}
}

// Удалённый, без коммитов, игнорируемый, двоичный, с пробелом и не-ASCII в имени;
// настройки git пользователя (без префиксов, цвет, внешний диф) разбору не мешают.
func TestWorkingChangesKinds(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	git := chgGit(e, e.root)
	git("init", "-q")
	git("config", "diff.noprefix", "true")
	git("config", "color.ui", "always")
	git("config", "diff.external", "false")
	e.write(".gitignore", "out/\n")
	e.write("gone.go", "x\n")
	e.write("keep.go", "1\n")
	e.must(os.MkdirAll(e.path("out"), 0o755))
	e.write("out/build.log", "ignored\n")
	ctx := context.Background()

	// Коммитов ещё нет: всё — новые файлы.
	got, err := e.svc.WorkingChanges(ctx, e.root)
	if err != nil {
		t.Fatal(err)
	}
	if p := chgPaths(got); !slices.Equal(p, []string{".gitignore", "gone.go", "keep.go"}) {
		t.Fatalf("без коммитов: %v", p)
	}

	git("add", "-A")
	git("commit", "-qm", "init")
	e.must(os.Remove(e.path("gone.go")))
	e.write("keep.go", "1\n2\n")
	e.write("a b.go", "s\n")
	e.write("файл.go", "ф")
	e.must(os.WriteFile(e.path("bin.dat"), []byte{0, 1, 2}, 0o644))
	got, err = e.svc.WorkingChanges(ctx, e.root)
	if err != nil {
		t.Fatal(err)
	}
	if p := chgPaths(got); !slices.Equal(p, []string{"a b.go", "bin.dat", "gone.go", "keep.go", "файл.go"}) {
		t.Fatalf("пути: %v", p)
	}
	if g := chgFile(t, got, "gone.go"); g.Removed != 1 || !strings.Contains(g.Patch, "deleted file") {
		t.Errorf("удалённый: %+v", g)
	}
	if k := chgFile(t, got, "keep.go"); k.Added != 1 || k.Removed != 0 || strings.Contains(k.Patch, "\x1b[") {
		t.Errorf("изменённый: %+v", k)
	}
	if b := chgFile(t, got, "bin.dat"); !b.Binary || b.Added != 0 {
		t.Errorf("двоичный: %+v", b)
	}
	// Файл без перевода строки в конце — с пометкой git.
	if f := chgFile(t, got, "файл.go"); f.Added != 1 || !strings.Contains(f.Patch, "+ф\n\\ No newline at end of file") {
		t.Errorf("без перевода строки: %q", f.Patch)
	}
}

// Проект в подкаталоге репозитория: пути от проекта, файлы вне проекта не видны.
func TestWorkingChangesSubdir(t *testing.T) {
	t.Parallel()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	git := chgGit(e, top)
	sub := filepath.Join(top, "svc")
	for name, text := range map[string]string{"outside.go": "o\n", "svc/in.go": "i\n"} {
		e.must(os.MkdirAll(filepath.Dir(filepath.Join(top, name)), 0o755))
		e.must(os.WriteFile(filepath.Join(top, name), []byte(text), 0o644))
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "init")
	for name, text := range map[string]string{"outside.go": "o2\n", "svc/in.go": "i2\n", "svc/new.go": "n\n", "other.go": "x\n"} {
		e.must(os.WriteFile(filepath.Join(top, name), []byte(text), 0o644))
	}
	got, err := e.svc.WorkingChanges(context.Background(), sub)
	if err != nil {
		t.Fatal(err)
	}
	if p := chgPaths(got); !slices.Equal(p, []string{"in.go", "new.go"}) {
		t.Fatalf("пути: %v", p)
	}
}

// Большой диф показывается без строк, со счётом; файлов не больше MaxChangeFiles.
func TestWorkingChangesLimits(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	git := chgGit(e, e.root)
	git("init", "-q")
	e.write("big.txt", "a\n")
	git("add", "-A")
	git("commit", "-qm", "init")
	line := strings.Repeat("x", 99) + "\n"
	e.write("big.txt", strings.Repeat(line, chat.MaxPatch/100+10))
	e.write("huge.txt", strings.Repeat(line, chat.MaxPatch/100+10))
	got, err := e.svc.WorkingChanges(context.Background(), e.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"big.txt", "huge.txt"} {
		f := chgFile(t, got, name)
		if !f.Large || len(f.Patch) > 1000 || strings.Contains(f.Patch, "@@") {
			t.Errorf("%s: large=%v len=%d", name, f.Large, len(f.Patch))
		}
	}
	if f := chgFile(t, got, "big.txt"); f.Added != chat.MaxPatch/100+10 || f.Removed != 1 {
		t.Errorf("счёт строк большого дифа: %+v", f.Added)
	}

	e.must(os.MkdirAll(e.path("many"), 0o755))
	for i := range chat.MaxChangeFiles + 5 {
		e.write(fmt.Sprintf("many/%04d.txt", i), "x\n")
	}
	got, err = e.svc.WorkingChanges(context.Background(), e.root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != chat.MaxChangeFiles || got.Omitted != 7 {
		t.Fatalf("файлов %d, не показано %d", len(got.Files), got.Omitted)
	}
}

// Снимки диалога убраны сроком хранения, а теневой репозиторий проекта жив.
func TestSessionChangesExpired(t *testing.T) {
	t.Parallel()
	e, _ := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("старый"),
		chtCalls(chtCall("w2", "write_file", `{"path":"b.go","content":"b1"}`)), chtText("свежий"),
	)
	ctx := context.Background()
	e.clock = func() time.Time { return time.Now().Add(-chat.SnapshotRetention - time.Hour) }
	e.restart()
	old := e.create()
	rvtTurn(e, old, 1, "давно", 0)
	e.clock = nil
	e.restart()
	fresh := e.create()
	rvtTurn(e, fresh, 1, "сейчас", 0)
	e.must(e.svc.Cleanup(ctx))
	got, err := e.svc.SessionChanges(ctx, old)
	if err != nil || !strings.Contains(got.Unavailable, "30 days") || len(got.Files) != 0 {
		t.Fatalf("старый: %+v %v", got, err)
	}
	if got, err := e.svc.SessionChanges(ctx, fresh); err != nil || !slices.Equal(chgPaths(got), []string{"b.go"}) {
		t.Fatalf("свежий: %+v %v", got, err)
	}
}

// Диф нового файла — тот же, что печатает git: одна строка, без перевода строки
// в конце, пустой, исполняемый, ссылка. Вложенный репозиторий не входит.
func TestWorkingChangesNewFilesLikeGit(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	git := chgGit(e, e.root)
	git("init", "-q")
	e.write("one.txt", "x\n")
	e.write("two.txt", "a\nb\n")
	e.write("tail.txt", "a\nb")
	e.write("empty.txt", "")
	e.write("run.sh", "#!/bin/sh\n")
	e.must(os.Chmod(e.path("run.sh"), 0o755))
	e.must(os.Symlink("one.txt", e.path("link")))
	e.must(os.MkdirAll(e.path("nested"), 0o755))
	chgGit(e, e.path("nested"))("init", "-q")
	e.write("nested/x.txt", "n\n")
	got, err := e.svc.WorkingChanges(context.Background(), e.root)
	if err != nil {
		t.Fatal(err)
	}
	if p := chgPaths(got); !slices.Equal(p, []string{"empty.txt", "link", "one.txt", "run.sh", "tail.txt", "two.txt"}) {
		t.Fatalf("пути: %v", p)
	}
	for _, f := range got.Files {
		cmd := exec.Command("git", "-c", "core.quotePath=false", "diff", "--no-index", "--no-color", "--", "/dev/null", f.Path)
		cmd.Dir = e.root
		out, _ := cmd.Output() // код 1 — есть различия
		var want []string
		for _, l := range strings.SplitAfter(string(out), "\n") {
			if !strings.HasPrefix(l, "index ") {
				want = append(want, l)
			}
		}
		if f.Patch != strings.Join(want, "") {
			t.Errorf("%s:\nнаш %q\ngit %q", f.Path, f.Patch, strings.Join(want, ""))
		}
	}
}

// Список изменений не переписывает индекс пользователя.
func TestWorkingChangesKeepsIndex(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	git := chgGit(e, e.root)
	git("init", "-q")
	e.write("a.go", "x\n")
	git("add", "-A")
	git("commit", "-qm", "init")
	old := time.Now().Add(-time.Hour)
	e.must(os.Chtimes(e.path(".git/index"), old, old))
	// Тот же текст, другое время: git status обновил бы данные файла в индексе.
	later := time.Now().Add(time.Minute)
	e.must(os.Chtimes(e.path("a.go"), later, later))
	if _, err := e.svc.WorkingChanges(context.Background(), e.root); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(e.path(".git/index"))
	e.must(err)
	if !st.ModTime().Equal(old) {
		t.Errorf("индекс переписан: %v", st.ModTime())
	}
}
