package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// Сторожевой тест языка (спека message-language): строковые литералы не-тестового кода —
// и сообщения пользователю, и тексты для модели — без кириллицы, без исключений.

// xlTranslated — каталоги пакетов (от корня репозитория), которые проверяет тест.
// Здесь все пакеты cmd/, internal/ и приложения gui/: каталог с не-тестовыми .go вне списка — сбой теста.
var xlTranslated = []string{
	"cmd/fibe",
	"gui",
	"gui/internal/app",
	"internal/core/bench",
	"internal/core/chat",
	"internal/core/chat/history",
	"internal/core/codex",
	"internal/core/codex/codextest",
	"internal/core/config",
	"internal/core/executor",
	"internal/core/files",
	"internal/core/gate",
	"internal/core/gitx",
	"internal/core/mcpserve",
	"internal/core/native",
	"internal/core/native/tools",
	"internal/core/persistent",
	"internal/core/planner",
	"internal/core/proc",
	"internal/core/review",
	"internal/core/run",
	"internal/core/runs",
	"internal/core/sandbox",
	"internal/core/secrets",
	"internal/core/scheduler",
	"internal/core/selector",
	"internal/core/skills",
	"internal/core/snapshot",
	"internal/core/stand",
	"internal/core/store",
	"internal/core/swarm",
	"internal/core/testauthor",
	"internal/core/timing",
	"internal/core/toolchain",
	"internal/core/tooldiag",
	"internal/core/webfetch",
	"internal/core/workspace",
	"internal/testgo",
}

// xlFinding — литерал с кириллицей.
type xlFinding struct {
	Line int
	Decl string
	Text string
}

// xlHasCyrillic сообщает, есть ли в строке кириллица.
func xlHasCyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

// xlRecvName возвращает имя типа получателя метода без указателя и параметров типа.
func xlRecvName(e ast.Expr) string {
	for {
		switch v := e.(type) {
		case *ast.StarExpr:
			e = v.X
		case *ast.ParenExpr:
			e = v.X
		case *ast.IndexExpr:
			e = v.X
		case *ast.IndexListExpr:
			e = v.X
		case *ast.Ident:
			return v.Name
		default:
			return ""
		}
	}
}

// xlCheckSource разбирает один исходник и возвращает все литералы с кириллицей.
func xlCheckSource(filename string, src []byte) (findings []xlFinding, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("разбор %s: %w", filename, err)
	}
	// scan обходит узел, принадлежащий объявлениям names (у одной спецификации var/const имён может быть несколько).
	scan := func(n ast.Node, names []string) {
		ast.Inspect(n, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			v, uerr := strconv.Unquote(lit.Value)
			if uerr != nil || !xlHasCyrillic(v) {
				return true
			}
			text := []rune(v)
			if len(text) > 60 {
				text = text[:60]
			}
			findings = append(findings, xlFinding{Line: fset.Position(lit.Pos()).Line, Decl: strings.Join(names, ","), Text: string(text)})
			return true
		})
	}
	for _, d := range f.Decls {
		switch decl := d.(type) {
		case *ast.FuncDecl:
			name := decl.Name.Name
			if decl.Recv != nil && len(decl.Recv.List) > 0 {
				name = xlRecvName(decl.Recv.List[0].Type) + "." + name
			}
			scan(decl, []string{name})
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					names := make([]string, 0, len(s.Names))
					for _, id := range s.Names {
						names = append(names, id.Name)
					}
					scan(s, names)
				case *ast.TypeSpec:
					scan(s, []string{s.Name.Name})
				}
			}
		}
	}
	return findings, nil
}

// xlRepoRoot поднимается от каталога теста до каталога с go.mod.
func xlRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("рабочий каталог: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod не найден выше каталога теста")
		}
		dir = parent
	}
}

// xlCheckTree проверяет пакеты translated под корнем root; возвращает описания нарушений (пусто — чисто).
func xlCheckTree(root string, translated []string) []string {
	var problems []string
	for _, dir := range translated {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil {
			problems = append(problems, fmt.Sprintf("xlTranslated: каталог %s: %v", dir, err))
			continue
		}
		sources := 0
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			sources++
			rel := dir + "/" + name
			src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				problems = append(problems, fmt.Sprintf("чтение %s: %v", rel, err))
				continue
			}
			findings, err := xlCheckSource(rel, src)
			if err != nil {
				problems = append(problems, err.Error())
				continue
			}
			for _, f := range findings {
				problems = append(problems, fmt.Sprintf("%s:%d: литерал с кириллицей в %s: %q — сообщения пользователю и тексты для модели пишутся по-английски", rel, f.Line, f.Decl, f.Text))
			}
		}
		if sources == 0 {
			problems = append(problems, fmt.Sprintf("xlTranslated: в каталоге %s нет не-тестовых файлов .go", dir))
		}
	}
	return problems
}

// xlUncovered возвращает каталоги под tops (от корня root) с не-тестовыми файлами .go, которых
// нет в translated. Каталоги testdata и с именем на "." или "_" пропускаются, как их пропускает go.
func xlUncovered(root string, tops, translated []string) ([]string, error) {
	covered := map[string]bool{}
	for _, dir := range translated {
		covered[dir] = true
	}
	found := map[string]bool{}
	for _, top := range tops {
		start := filepath.Join(root, filepath.FromSlash(top))
		err := filepath.WalkDir(start, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if p != start && (name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			rel, err := filepath.Rel(root, filepath.Dir(p))
			if err != nil {
				return err
			}
			if rel = filepath.ToSlash(rel); !covered[rel] {
				found[rel] = true
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("обход %s: %w", top, err)
		}
	}
	dirs := make([]string, 0, len(found))
	for dir := range found {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	return dirs, nil
}

// Пакеты чисты: ни одного литерала с кириллицей, и список пакетов полон.
func TestMessageLanguage(t *testing.T) {
	root := xlRepoRoot(t)
	for _, p := range xlCheckTree(root, xlTranslated) {
		t.Error(p)
	}
	missing, err := xlUncovered(root, []string{"cmd", "internal", "gui"}, xlTranslated)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range missing {
		t.Errorf("xlTranslated: каталога %s нет в списке, а в нём есть не-тестовые файлы .go — сообщения нового пакета тоже пишутся по-английски", dir)
	}
}

// xlTree раскладывает синтетическое дерево исходников во временном каталоге.
func xlTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// xlWantProblems требует ровно по одному нарушению на каждый ожидаемый фрагмент.
func xlWantProblems(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("ожидали нарушений: %d, получили %d: %q", len(want), len(got), got)
	}
	for i, w := range want {
		if !strings.Contains(got[i], w) {
			t.Fatalf("нарушение %d: ожидали фрагмент %q, получили %q", i, w, got[i])
		}
	}
}

// Дерево: чистый пакет, тестовые файлы и непереведённые пакеты не в счёт.
func TestXlCheckTreeClean(t *testing.T) {
	root := xlTree(t, map[string]string{
		"a/a.go":      "package a\n\n// комментарий\nconst p = \"prompt\"\n\nfunc f() string { return \"text\" }\n",
		"a/a_test.go": "package a\n\nconst msg = \"тестам можно\"\n",
		"a/notes.txt": "не исходник",
		"b/b.go":      "package b\n\nconst m = \"ещё не переведён\"\n",
	})
	xlWantProblems(t, xlCheckTree(root, []string{"a"}))
}

// Сценарии дерева: русский литерал — сообщение или промпт — называет файл и строку; пустой и
// отсутствующий каталог и неразбираемый файл — нарушения.
func TestXlCheckTreeProblems(t *testing.T) {
	root := xlTree(t, map[string]string{
		"a/a.go":      "package a\n\nfunc f() string {\n\treturn \"сообщение\"\n}\n",
		"a/c.go":      "package a\n\nconst prompt = \"Ты — судья\"\n",
		"b/b.go":      "package b\n\nconst m = \"ещё не переведён\"\n",
		"e/e_test.go": "package e\n",
		"s/s.go":      "package s\nfunc {",
	})
	xlWantProblems(t, xlCheckTree(root, []string{"a"}), "a/a.go:4: литерал с кириллицей в f: \"сообщение\"", "a/c.go:3: литерал с кириллицей в prompt: \"Ты — судья\"")
	xlWantProblems(t, xlCheckTree(root, []string{"e", "nodir", "s"}),
		"xlTranslated: в каталоге e нет не-тестовых файлов .go", "xlTranslated: каталог nodir", "разбор s/s.go")
}

// Сценарий «Пакет вне списка переведённых»: каталог с не-тестовым .go под cmd/ или internal/,
// которого нет в списке, назван; testdata, скрытые каталоги и каталоги из одних тестов не в счёт.
func TestXlUncovered(t *testing.T) {
	root := xlTree(t, map[string]string{
		"a/a.go":              "package a\n",
		"a/sub/s.go":          "package sub\n",
		"a/sub/z/deep.go":     "package z\n",
		"a/sub/testdata/t.go": "package t\n",
		"a/only/x_test.go":    "package only\n",
		"a/_skip/k.go":        "package k\n",
		"a/.hid/h.go":         "package h\n",
		"a/docs/readme.txt":   "не исходник",
		"a/zz.go":             "package a\n",
		"b/b.go":              "package b\n",
		"c/c.go":              "package c\n",
	})
	check := func(tops, translated []string, want string) {
		t.Helper()
		got, err := xlUncovered(root, tops, translated)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(got, " ") != want {
			t.Fatalf("tops=%v translated=%v: получили %v, ожидали %q", tops, translated, got, want)
		}
	}
	check([]string{"a", "b"}, []string{"a"}, "a/sub a/sub/z b")
	check([]string{"b", "a"}, nil, "a a/sub a/sub/z b")
	check([]string{"a", "b"}, []string{"a", "a/sub", "a/sub/z", "b", "c"}, "")
	if _, err := xlUncovered(root, []string{"a", "nodir"}, nil); err == nil {
		t.Fatal("отсутствующий каталог верхнего уровня — ошибка, а не «всё покрыто»")
	}
}

const xlSample = `package sample

import "fmt"

type T struct{}

var prompt = "Ты — судья"

const hint, other = "подсказка", "plain"

func (t *T) Ask() string { return "вопрос модели" }

func G[K comparable]() string {
	f := func() string { return "вложенный текст" }
	return f()
}

func plain() error {
	// комментарий по-русски литералом не считается
	return fmt.Errorf("create directory: %w", nil)
}

func bad() error {
	return fmt.Errorf("создание каталога: %w", nil)
}
`

// Сценарий «Новый русский текст сообщения»: находка — каждый литерал с кириллицей — в переменной, константе, методе, замыкании.
func TestXlCheckSourceReportsCyrillicLiterals(t *testing.T) {
	findings, err := xlCheckSource("sample.go", []byte(xlSample))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range findings {
		got = append(got, fmt.Sprintf("%d:%s", f.Line, f.Decl))
	}
	want := "7:prompt 9:hint,other 11:T.Ask 14:G 24:bad"
	if strings.Join(got, " ") != want {
		t.Fatalf("находки: %v, ожидали %s", got, want)
	}
}

// Исходник, который не разбирается, — ошибка, а не «чисто».
func TestXlCheckSourceParseError(t *testing.T) {
	if _, err := xlCheckSource("broken.go", []byte("package sample\nfunc {")); err == nil {
		t.Fatal("ожидали ошибку разбора")
	}
}
