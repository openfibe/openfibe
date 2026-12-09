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

// Сторожевой тест языка сообщений (спека message-language): строковые литералы
// не-тестового кода переведённых пакетов — без кириллицы, кроме текстов для модели.

// xlTranslated — каталоги пакетов (от корня репозитория), сообщения которых уже переведены.
// Здесь все пакеты cmd/ и internal/: каталог с не-тестовыми .go вне списка — сбой теста.
var xlTranslated = []string{
	"cmd/fibe",
	"internal/core/bench",
	"internal/core/config",
	"internal/core/executor",
	"internal/core/gate",
	"internal/core/gitx",
	"internal/core/native",
	"internal/core/native/tools",
	"internal/core/planner",
	"internal/core/proc",
	"internal/core/run",
	"internal/core/sandbox",
	"internal/core/selector",
	"internal/core/skills",
	"internal/core/stand",
	"internal/core/store",
	"internal/core/swarm",
	"internal/core/testauthor",
}

// xlModelText — места «текст для модели»: путь файла (от корня репозитория) → имена
// объявлений верхнего уровня (функция, метод как Тип.Метод, переменная, константа, тип)
// либо "*" для файла целиком. Литералы с кириллицей допустимы только здесь.
var xlModelText = map[string][]string{
	// Промпт задачи бенча.
	"internal/core/bench/prompt.go": {"Prompt"},
	// Заглушки конденсации в переписке с моделью.
	"internal/core/native/condense.go": {"skillMarker", "condenseToolResult", "condenseSkillResult", "condenseAssistantContent", "condenseToolUseInput"},
	// Системный промпт, тексты структурированного ответа и инструмента invoke_skill.
	"internal/core/native/native.go": {
		"systemPrompt", "schemaSystemNote", "structuredOutputDescription", "attemptCompletionWithSchemaNote",
		"structuredOutputReminder", "skillCatalogSection", "invokeSkillSpec", "invokeSkillResult",
		"truncateSkillBody", "checkStructuredInput",
	},
	// Описания, схемы и собственные ошибки инструментов (результат вызова для модели).
	"internal/core/native/tools/tools.go": {
		"schemas", "descriptions", "Set.exec", "badInput", "Set.resolve", "checkInside", "Set.readFile",
		"Set.writeFile", "Set.editFile", "applyEdit", "errStopWalk", "Set.grep", "Set.glob", "Set.terminal", "Set.checkTerminalArgs", "truncate",
	},
	// Схема и промпт планировщика, подсказки классов.
	"internal/core/planner/planner.go": {"schema", "BuildPrompt", "classHints"},
	// Приписки к тексту задачи роя, замечания для repair(1), промпт критика-консультанта.
	"internal/core/run/plan.go": {"originalRequestHeader"},
	"internal/core/run/run.go":  {"frozenTestsNote", "gateFailureHeader", "allAttemptsFailedNote", "advisoryCriticPrompt"},
	// Промпты автора зондов и судьи.
	"internal/core/selector/selector.go": {"probeAuthorPrompt", "buildJudgePrompt"},
	// Заголовок блока скиллов в тексте задачи — его читает модель.
	"internal/core/skills/skills.go": {"skillBlockHeader"},
	// Ракурсы роя и заголовок замечаний предыдущей проверки.
	"internal/core/swarm/swarm.go": {"LensInstruction", "repairFeedbackHeader"},
	// Промпт автора тестов.
	"internal/core/testauthor/testauthor.go": {"authorPrompt"},
}

// xlFinding — литерал с кириллицей вне разрешённых объявлений.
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

// xlCheckSource разбирает один исходник и возвращает литералы с кириллицей вне объявлений
// из allowed и те записи allowed, под которыми таких литералов не нашлось (устаревшие).
func xlCheckSource(filename string, src []byte, allowed []string) (findings []xlFinding, stale []string, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, nil, fmt.Errorf("разбор %s: %w", filename, err)
	}
	allow := map[string]bool{}
	for _, a := range allowed {
		allow[a] = true
	}
	used := map[string]bool{}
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
			if allow["*"] {
				used["*"] = true
				return true
			}
			permitted := false
			for _, name := range names {
				if allow[name] {
					used[name] = true
					permitted = true
				}
			}
			if !permitted {
				text := []rune(v)
				if len(text) > 60 {
					text = text[:60]
				}
				findings = append(findings, xlFinding{Line: fset.Position(lit.Pos()).Line, Decl: strings.Join(names, ","), Text: string(text)})
			}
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
	for _, a := range allowed {
		if !used[a] {
			stale = append(stale, a)
		}
	}
	sort.Strings(stale)
	return findings, stale, nil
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

// xlCheckTree проверяет пакеты translated под корнем root и перечень modelText; возвращает
// описания нарушений (пусто — чисто).
func xlCheckTree(root string, translated []string, modelText map[string][]string) []string {
	var problems []string
	seen := map[string]bool{}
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
			seen[rel] = true
			src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				problems = append(problems, fmt.Sprintf("чтение %s: %v", rel, err))
				continue
			}
			findings, stale, err := xlCheckSource(rel, src, modelText[rel])
			if err != nil {
				problems = append(problems, err.Error())
				continue
			}
			for _, f := range findings {
				problems = append(problems, fmt.Sprintf("%s:%d: литерал с кириллицей в %s: %q — сообщения пользователю пишутся по-английски; текст для модели вносится в xlModelText", rel, f.Line, f.Decl, f.Text))
			}
			for _, st := range stale {
				problems = append(problems, fmt.Sprintf("xlModelText[%q]: запись %q устарела — литералов с кириллицей под ней нет", rel, st))
			}
		}
		if sources == 0 {
			problems = append(problems, fmt.Sprintf("xlTranslated: в каталоге %s нет не-тестовых файлов .go", dir))
		}
	}
	rels := make([]string, 0, len(modelText))
	for rel := range modelText {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		if !seen[rel] {
			problems = append(problems, fmt.Sprintf("xlModelText[%q]: файла нет среди переведённых пакетов (записи %v)", rel, modelText[rel]))
		}
		if len(modelText[rel]) == 0 {
			problems = append(problems, fmt.Sprintf("xlModelText[%q]: пустая запись", rel))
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
				if p != start && (name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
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

// Переведённые пакеты чисты: ни одного литерала с кириллицей вне перечня «текст для модели»,
// и сам перечень не устарел.
func TestMessageLanguage(t *testing.T) {
	root := xlRepoRoot(t)
	for _, p := range xlCheckTree(root, xlTranslated, xlModelText) {
		t.Error(p)
	}
	missing, err := xlUncovered(root, []string{"cmd", "internal"}, xlTranslated)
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
		"a/a.go":      "package a\n\nconst p = \"промпт\"\n\nfunc f() string { return \"text\" }\n",
		"a/a_test.go": "package a\n\nconst msg = \"тестам можно\"\n",
		"a/notes.txt": "не исходник",
		"b/b.go":      "package b\n\nconst m = \"ещё не переведён\"\n",
	})
	xlWantProblems(t, xlCheckTree(root, []string{"a"}, map[string][]string{"a/a.go": {"p"}}))
}

// Сценарии дерева: русский литерал называет файл и строку; устаревшая запись, запись о файле
// вне переведённых пакетов, пустая запись, пустой и отсутствующий каталог — нарушения.
func TestXlCheckTreeProblems(t *testing.T) {
	root := xlTree(t, map[string]string{
		"a/a.go":      "package a\n\nfunc f() string {\n\treturn \"сообщение\"\n}\n",
		"a/c.go":      "package a\n\nfunc g() string { return \"text\" }\n",
		"b/b.go":      "package b\n\nconst m = \"ещё не переведён\"\n",
		"e/e_test.go": "package e\n",
		"s/s.go":      "package s\nfunc {",
	})
	xlWantProblems(t, xlCheckTree(root, []string{"a"}, nil), "a/a.go:4: литерал с кириллицей в f: \"сообщение\"")
	xlWantProblems(t, xlCheckTree(root, []string{"a"}, map[string][]string{"a/a.go": {"f"}, "a/c.go": {"g"}}),
		"xlModelText[\"a/c.go\"]: запись \"g\" устарела")
	xlWantProblems(t, xlCheckTree(root, []string{"a"}, map[string][]string{"a/a.go": {"f"}, "b/b.go": {"m"}, "a/none.go": {"x"}}),
		"xlModelText[\"a/none.go\"]: файла нет среди переведённых пакетов", "xlModelText[\"b/b.go\"]: файла нет среди переведённых пакетов")
	xlWantProblems(t, xlCheckTree(root, []string{"a"}, map[string][]string{"a/a.go": {"f"}, "a/c.go": {}}),
		"xlModelText[\"a/c.go\"]: пустая запись")
	xlWantProblems(t, xlCheckTree(root, []string{"e", "nodir", "s"}, nil),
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

// Сценарий «Новый русский текст сообщения»: литерал вне перечня — находка с номером строки.
func TestXlCheckSourceReportsCyrillicLiteral(t *testing.T) {
	findings, stale, err := xlCheckSource("sample.go", []byte(xlSample), []string{"prompt", "hint", "T.Ask", "G"})
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 0 {
		t.Fatalf("устаревших записей быть не должно: %v", stale)
	}
	if len(findings) != 1 {
		t.Fatalf("ожидали одну находку, получили %+v", findings)
	}
	f := findings[0]
	if f.Line != 24 || f.Decl != "bad" || !strings.HasPrefix(f.Text, "создание каталога") {
		t.Fatalf("находка должна называть строку 24 и функцию bad, получили %+v", f)
	}
}

// Без перечня находкой становится каждый литерал с кириллицей — в переменной, константе, методе, замыкании.
func TestXlCheckSourceWithoutAllowList(t *testing.T) {
	findings, _, err := xlCheckSource("sample.go", []byte(xlSample), nil)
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

// Запись "*" разрешает файл целиком.
func TestXlCheckSourceWholeFile(t *testing.T) {
	findings, stale, err := xlCheckSource("sample.go", []byte(xlSample), []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 0 || len(stale) != 0 {
		t.Fatalf("файл целиком разрешён: находки %+v, устаревшие %v", findings, stale)
	}
}

// Сценарий «Устаревшая запись перечня»: объявление без кириллицы или несуществующее — названо.
func TestXlCheckSourceStaleEntries(t *testing.T) {
	_, stale, err := xlCheckSource("sample.go", []byte(xlSample), []string{"prompt", "plain", "missing", "other"})
	if err != nil {
		t.Fatal(err)
	}
	// other делит спецификацию с hint: литерал "подсказка" лежит под обоими именами.
	if strings.Join(stale, " ") != "missing plain" {
		t.Fatalf("устаревшие записи: %v, ожидали missing и plain", stale)
	}
	clean := "package sample\n\nfunc f() string { return \"text\" }\n"
	_, stale, err = xlCheckSource("clean.go", []byte(clean), []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(stale) != 1 || stale[0] != "*" {
		t.Fatalf("\"*\" для файла без кириллицы — устаревшая запись, получили %v", stale)
	}
}

// Исходник, который не разбирается, — ошибка, а не «чисто».
func TestXlCheckSourceParseError(t *testing.T) {
	if _, _, err := xlCheckSource("broken.go", []byte("package sample\nfunc {"), nil); err == nil {
		t.Fatal("ожидали ошибку разбора")
	}
}
