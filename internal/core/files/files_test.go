package files_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/files"
)

// flsRepo — рабочая копия git в t.TempDir с файлами name→содержимое; tracked — что закоммитить.
func flsRepo(t *testing.T, fs map[string]string, tracked ...string) string {
	t.Helper()
	root := t.TempDir()
	flsGit(t, root, "init", "-q")
	for name, body := range fs {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if len(tracked) > 0 {
		flsGit(t, root, append([]string{"add", "-f", "--"}, tracked...)...)
		flsGit(t, root, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "init")
	}
	return root
}

func flsGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func flsNames(es []files.Entry) []string {
	var out []string
	for _, e := range es {
		s := e.Name + ":" + string(e.Kind)
		if e.Ignored {
			s += ":ignored"
		}
		out = append(out, s)
	}
	return out
}

// Дерево: каталоги первыми, .git не виден, игнорируемое скрыто до переключателя.
func TestListHidesIgnored(t *testing.T) {
	root := flsRepo(t, map[string]string{
		".gitignore":     "build/\n*.log\nkept.log\n",
		"b.go":           "package b\n",
		"A.go":           "package a\n",
		"kept.log":       "tracked anyway\n",
		"run.log":        "noise\n",
		"build/out.bin":  "x",
		"cmd/main.go":    "package main\n",
		"new.txt":        "untracked\n",
		"zdir/inner.txt": "z",
	}, ".gitignore", "b.go", "A.go", "kept.log", "cmd/main.go")
	ctx := context.Background()

	got, err := files.List(ctx, root, "", false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"cmd:dir", "zdir:dir", ".gitignore:file", "A.go:file", "b.go:file", "kept.log:file", "new.txt:file"}
	if !reflect.DeepEqual(flsNames(got.Entries), want) {
		t.Fatalf("без игнорируемых: %q, want %q", flsNames(got.Entries), want)
	}

	got, err = files.List(ctx, root, "", true)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"build:dir:ignored", "cmd:dir", "zdir:dir", ".gitignore:file", "A.go:file", "b.go:file", "kept.log:file", "new.txt:file", "run.log:file:ignored"}
	if !reflect.DeepEqual(flsNames(got.Entries), want) {
		t.Fatalf("с игнорируемыми: %q, want %q", flsNames(got.Entries), want)
	}
	for _, e := range got.Entries {
		if e.Name == "A.go" && (e.Path != "A.go" || e.Size != int64(len("package a\n"))) {
			t.Fatalf("A.go: %+v", e)
		}
	}

	// Внутри игнорируемого каталога всё игнорируемое; без переключателя каталог пуст.
	in, err := files.List(ctx, root, "build", true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(flsNames(in.Entries), []string{"out.bin:file:ignored"}) || in.Entries[0].Path != "build/out.bin" {
		t.Fatalf("build: %+v", in.Entries)
	}
	if in, err = files.List(ctx, root, "build", false); err != nil || len(in.Entries) != 0 {
		t.Fatalf("build без переключателя: %+v, %v", in.Entries, err)
	}
	sub, err := files.List(ctx, root, "cmd", false)
	if err != nil || !reflect.DeepEqual(flsNames(sub.Entries), []string{"main.go:file"}) || sub.Entries[0].Path != "cmd/main.go" {
		t.Fatalf("cmd: %+v, %v", sub.Entries, err)
	}
}

// Ссылка наружу видна ссылкой и не открывается; ссылка внутрь ведёт к цели.
func TestLinksOutsideStayClosed(t *testing.T) {
	root := flsRepo(t, map[string]string{"a.go": "package a\n", "docs/x.md": "# x\n"}, "a.go")
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"in.go":    "a.go",
		"indir":    "docs",
		"outfile":  filepath.Join(out, "secret.txt"),
		"outdir":   out,
		"up":       "../",
		"broken":   "nowhere",
		"docs/rel": "../../" + filepath.Base(out),
	} {
		if err := os.Symlink(target, filepath.Join(root, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	got, err := files.List(ctx, root, "", false)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]files.Entry{}
	for _, e := range got.Entries {
		kinds[e.Name] = e
	}
	for name, want := range map[string]files.Kind{
		"in.go": files.KindFile, "indir": files.KindDir,
		"outfile": files.KindOutside, "outdir": files.KindOutside, "up": files.KindOutside, "broken": files.KindOutside,
	} {
		e := kinds[name]
		if e.Kind != want || e.Target == "" {
			t.Fatalf("%s: %+v, want kind %s with target", name, e, want)
		}
	}
	if e := kinds["a.go"]; e.Target != "" {
		t.Fatalf("обычный файл с целью: %+v", e)
	}

	if c, err := files.Read(ctx, root, "in.go"); err != nil || c.Text != "package a\n" {
		t.Fatalf("ссылка внутрь: %+v, %v", c, err)
	}
	for _, p := range []string{"outfile", "outdir/secret.txt", "up/" + filepath.Base(root) + "/a.go", "broken", "docs/rel/secret.txt", "../" + filepath.Base(root) + "/a.go", "/etc/hosts", "outdir"} {
		if _, err := files.Read(ctx, root, p); !errors.Is(err, files.ErrOutside) {
			t.Fatalf("%s: %v, want ErrOutside", p, err)
		}
	}
	// Каталог через ссылку внутрь: пути — как их видит дерево, через ссылку.
	if in, err := files.List(ctx, root, "indir", false); err != nil || len(in.Entries) != 2 || in.Entries[0].Path != "indir/rel" || in.Entries[0].Kind != files.KindOutside || in.Entries[1].Path != "indir/x.md" {
		t.Fatalf("каталог через ссылку: %+v, %v", in, err)
	}
	if p, err := files.Path(root, "in.go"); err != nil || filepath.Base(p) != "a.go" {
		t.Fatalf("путь ссылки внутрь: %s, %v", p, err)
	}
	if _, err := files.Path(root, "outfile"); !errors.Is(err, files.ErrOutside) {
		t.Fatalf("путь ссылки наружу: %v", err)
	}
	if _, err := files.List(ctx, root, "outdir", true); !errors.Is(err, files.ErrOutside) {
		t.Fatalf("список за ссылкой наружу: %v", err)
	}
}

// Двоичный назван двоичным с размером; большой обрезан до 5 МиБ с отметкой.
func TestReadBinaryAndLarge(t *testing.T) {
	// Граница 5 МиБ приходится на середину буквы: обрезка не рвёт UTF-8.
	big := "x" + strings.Repeat("я", files.MaxView/2) + "tail"
	root := flsRepo(t, map[string]string{
		"logo.png": "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR",
		"big.txt":  big,
		"a.go":     "package a\n",
	})
	ctx := context.Background()

	c, err := files.Read(ctx, root, "logo.png")
	if err != nil || !c.Binary || c.Text != "" || c.Size != 16 || c.Truncated {
		t.Fatalf("двоичный: %+v, %v", c, err)
	}
	c, err = files.Read(ctx, root, "big.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !c.Truncated || c.Binary || c.Size != int64(len(big)) || len(c.Text) > files.MaxView || len(c.Text) < files.MaxView-3 || !utf8.ValidString(c.Text) {
		t.Fatalf("большой: size %d, text %d, truncated %v, utf8 %v", c.Size, len(c.Text), c.Truncated, utf8.ValidString(c.Text))
	}
	c, err = files.Read(ctx, root, "a.go")
	if err != nil || c.Text != "package a\n" || c.Truncated || c.Binary || c.Path != "a.go" || c.Version == "" {
		t.Fatalf("обычный: %+v, %v", c, err)
	}
	if _, err := files.Read(ctx, root, "nope.go"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("нет файла: %v", err)
	}
	if _, err := files.Read(ctx, root, ""); err == nil {
		t.Fatal("каталог прочитан как файл")
	}
	// Именованный канал не открывается: открытие ждало бы пишущего вечно.
	if out, err := exec.Command("mkfifo", filepath.Join(root, "pipe")).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, out)
	}
	done := make(chan error, 1)
	go func() { _, err := files.Read(ctx, root, "pipe"); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("канал прочитан")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("чтение канала зависло")
	}
}

// Версия меняется после записи: окно по ней перечитывает открытый файл.
func TestVersionChangesOnWrite(t *testing.T) {
	root := flsRepo(t, map[string]string{"a.go": "package a\n"})
	v1, err := files.Version(root, "a.go")
	if err != nil || v1 == "" {
		t.Fatal(v1, err)
	}
	if v, _ := files.Version(root, "a.go"); v != v1 {
		t.Fatalf("версия без записи сменилась: %s, %s", v1, v)
	}
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v2, err := files.Version(root, "a.go"); err != nil || v2 == v1 {
		t.Fatalf("версия после записи: %s → %s, %v", v1, v2, err)
	}
	if _, err := files.Version(root, "../x"); !errors.Is(err, files.ErrOutside) {
		t.Fatalf("версия снаружи: %v", err)
	}
}

// Поиск по содержимому: отслеживаемые и новые файлы, без игнорируемых и двоичных.
func TestGrep(t *testing.T) {
	root := flsRepo(t, map[string]string{
		".gitignore":  "*.log\n",
		"a.go":        "package a\n// Limiter here\n",
		"new file.go": "limiter\n",
		"файл.go":     "x LIMITER y\n",
		"run.log":     "limiter\n",
		"bin.dat":     "limiter\x00\x01",
		"other/b.txt": "nothing  x\nxzy\n",
	}, ".gitignore", "a.go")
	ctx := context.Background()

	got, err := files.Grep(ctx, root, "limiter", false)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, m := range got.Matches {
		lines = append(lines, m.Path+":"+strconv.Itoa(m.Line)+":"+m.Text)
	}
	want := []string{"a.go:2:// Limiter here", "new file.go:1:limiter", "файл.go:1:x LIMITER y"}
	if !reflect.DeepEqual(lines, want) || got.Truncated {
		t.Fatalf("поиск: %q (truncated %v), want %q", lines, got.Truncated, want)
	}

	got, err = files.Grep(ctx, root, "Limiter", true)
	if err != nil || len(got.Matches) != 1 || got.Matches[0].Path != "a.go" {
		t.Fatalf("с учётом регистра: %+v, %v", got.Matches, err)
	}
	got, err = files.Grep(ctx, root, "absent-word", false)
	if err != nil || len(got.Matches) != 0 {
		t.Fatalf("нет совпадений: %+v, %v", got, err)
	}
	if got, err = files.Grep(ctx, root, "  ", false); err != nil || len(got.Matches) != 0 {
		t.Fatalf("пустой запрос: %+v, %v", got, err)
	}
	// Шаблон — строка как есть, не регулярное выражение и не флаг.
	if got, err = files.Grep(ctx, root, "--version", false); err != nil || len(got.Matches) != 0 {
		t.Fatalf("запрос как флаг: %+v, %v", got, err)
	}
	if got, err = files.Grep(ctx, root, "x.y", false); err != nil || len(got.Matches) != 0 {
		t.Fatalf("запрос как выражение: %+v, %v", got, err)
	}
}

// Много совпадений: список обрезан с отметкой, длинная строка укорочена.
func TestGrepLimits(t *testing.T) {
	hits := strings.Repeat("hit\n", files.MaxPerFile)
	fs := map[string]string{"long.txt": "hit" + strings.Repeat("я", 5000) + "\n"}
	for i := range files.MaxMatches/files.MaxPerFile + 1 {
		fs["many"+strconv.Itoa(i)+".txt"] = hits
	}
	root := flsRepo(t, fs)
	got, err := files.Grep(context.Background(), root, "hit", false)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncated || len(got.Matches) != files.MaxMatches {
		t.Fatalf("обрезка: %d совпадений, truncated %v", len(got.Matches), got.Truncated)
	}
	if m := got.Matches[0]; m.Path != "long.txt" || len(m.Text) > files.MaxMatchText+len("…") || !strings.HasSuffix(m.Text, "…") || !utf8.ValidString(m.Text) {
		t.Fatalf("длинная строка: %s, %d", m.Path, len(m.Text))
	}

	// В одном файле больше совпадений, чем берётся с файла: тоже отметка.
	root = flsRepo(t, map[string]string{"one.txt": hits + "hit\n"})
	got, err = files.Grep(context.Background(), root, "hit", false)
	if err != nil || !got.Truncated || len(got.Matches) != files.MaxPerFile {
		t.Fatalf("один файл: %d, truncated %v, %v", len(got.Matches), got.Truncated, err)
	}
}

// Огромный каталог отдаётся частью, остальное посчитано.
func TestListOmitsBeyondLimit(t *testing.T) {
	root := flsRepo(t, nil)
	for i := range files.MaxEntries + 7 {
		if err := os.WriteFile(filepath.Join(root, "f"+strconv.Itoa(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := files.List(context.Background(), root, "", false)
	if err != nil || len(got.Entries) != files.MaxEntries || got.Omitted != 7 {
		t.Fatalf("%d строк, пропущено %d, %v", len(got.Entries), got.Omitted, err)
	}
}

// Проект — подкаталог рабочей копии: пути от проекта, правила игнорирования всей копии.
func TestProjectInsideRepo(t *testing.T) {
	top := flsRepo(t, map[string]string{".gitignore": "*.log\n", "other.go": "needle\n", "sub/a.go": "needle\n", "sub/x.log": "needle\n"}, ".gitignore")
	root := filepath.Join(top, "sub")
	ctx := context.Background()
	got, err := files.List(ctx, root, "", false)
	if err != nil || !reflect.DeepEqual(flsNames(got.Entries), []string{"a.go:file"}) || got.Entries[0].Path != "a.go" {
		t.Fatalf("список: %+v, %v", got, err)
	}
	m, err := files.Grep(ctx, root, "needle", false)
	if err != nil || len(m.Matches) != 1 || m.Matches[0].Path != "a.go" {
		t.Fatalf("поиск: %+v, %v", m, err)
	}
	if _, err := files.Read(ctx, root, "../other.go"); !errors.Is(err, files.ErrOutside) {
		t.Fatalf("соседний файл копии: %v", err)
	}
}

// Картинка проекта для документа: известный тип, не больше предела, не снаружи.
func TestImage(t *testing.T) {
	png := "\x89PNG\r\n\x1a\n\x00"
	root := flsRepo(t, map[string]string{"docs/a.png": png, "b.SVG": "<svg/>", "c.txt": "x", "d.png": strings.Repeat("x", files.MaxImage+1)})
	img, err := files.Image(root, "docs/a.png")
	if err != nil || img.Mime != "image/png" || string(img.Data) != png {
		t.Fatalf("png: %+v, %v", img, err)
	}
	if img, err := files.Image(root, "b.SVG"); err != nil || img.Mime != "image/svg+xml" {
		t.Fatalf("svg: %+v, %v", img, err)
	}
	if _, err := files.Image(root, "c.txt"); err == nil || !strings.Contains(err.Error(), "not an image") {
		t.Fatalf("текст: %v", err)
	}
	if _, err := files.Image(root, "d.png"); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("большая: %v", err)
	}
	if _, err := files.Image(root, "../x.png"); !errors.Is(err, files.ErrOutside) {
		t.Fatalf("снаружи: %v", err)
	}
}
