package toolchain

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// projectList — «каталог:набор» подпроектов по порядку.
func projectList(ps []Toolchain) string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Dir+":"+p.Name)
	}
	return strings.Join(out, " ")
}

// Спека project-toolchain «Подпроекты».
func TestProjects(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		files []string
		want  string
	}{
		// Монорепозиторий Go под go.work: go.work не манифест.
		{[]string{"go.work", "svc/a/go.mod", "svc/b/go.mod"}, "svc/a:go svc/b:go"},
		// Зависимости не подпроекты.
		{[]string{"web/package.json", "web/node_modules/x/package.json"}, "web:node"},
		// Каталог двух наборов не подпроект.
		{[]string{"tool/go.mod", "tool/package.json", "web/package.json"}, "web:node"},
		// requirements.txt — слабый манифест.
		{[]string{"ml/requirements.txt", "api/go.mod", "api/requirements.txt"}, "api:go ml:python"},
		// Вложенный подпроект — отдельный.
		{[]string{"web/package.json", "web/app/package.json"}, "web:node web/app:node"},
		// Пропуск vendor, testdata, скрытых каталогов и опасных имён.
		{[]string{"vendor/x/go.mod", "a/testdata/go.mod", ".tools/go.mod", "b c/go.mod", "-x/go.mod", "ok/go.mod"}, "ok:go"},
		// Корень в список не входит.
		{[]string{"go.mod", "web/package.json"}, "web:node"},
	}
	for _, c := range cases {
		ps, err := Projects(ctx, tcRepo(t, c.files), "")
		if err != nil {
			t.Fatalf("%v: %v", c.files, err)
		}
		if got := projectList(ps); got != c.want {
			t.Errorf("%v: projects %q, want %q", c.files, got, c.want)
		}
	}
}

// Спека project-toolchain «Только requirements.txt» и «requirements.txt рядом с go.mod».
func TestResolveWeakManifest(t *testing.T) {
	ctx := context.Background()
	tc, err := Resolve(ctx, tcRepo(t, []string{"requirements.txt"}), nil)
	if err != nil || tc.Name != "python" || tc.Dir != "" {
		t.Fatalf("requirements.txt only: %+v %v", tc, err)
	}
	tc, err = Resolve(ctx, tcRepo(t, []string{"go.mod", "requirements.txt"}), nil)
	if err != nil || tc.Name != "go" || tc.Source != "manifest go.mod" {
		t.Fatalf("go.mod + requirements.txt: %+v %v", tc, err)
	}
}

// Спека project-toolchain «Единственный подпроект» и «Проверка Node в подкаталоге».
func TestResolveSingleSubproject(t *testing.T) {
	tc, err := Resolve(context.Background(), tcRepo(t, []string{"frontend/package.json", "frontend/package-lock.json"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tc.Name != "node" || tc.Dir != "frontend" || tc.Check != "cd './frontend' && npm test" ||
		tc.Setup != "cd './frontend' && npm ci --no-audit --no-fund" || strings.Join(tc.Deps, ",") != "frontend/node_modules" ||
		tc.Source != "manifest frontend/package.json" || !strings.HasPrefix(tc.TestHint, "The project is in frontend/") || tc.Probes {
		t.Fatalf("subproject toolchain: %+v", tc)
	}
	// Lock-файл ищется в каталоге подпроекта.
	tc, _ = Resolve(context.Background(), tcRepo(t, []string{"frontend/package.json", "package-lock.json"}), nil)
	if tc.Setup != "cd './frontend' && npm install --no-audit --no-fund" {
		t.Fatalf("lock outside the subproject: %q", tc.Setup)
	}
	g, err := Resolve(context.Background(), tcRepo(t, []string{"svc/api/go.mod"}), nil)
	if err != nil || g.Probes || !g.GoSyntax || g.Check != "cd './svc/api' && "+goCheck {
		t.Fatalf("go subproject: %+v %v", g, err)
	}
}

// Несколько подпроектов — ProjectsError, он же ErrNoToolchain; 20 первых и число.
func TestResolveSeveralProjects(t *testing.T) {
	var files []string
	for i := range 25 {
		files = append(files, fmt.Sprintf("p%02d/package.json", i))
	}
	_, err := Resolve(context.Background(), tcRepo(t, files), nil)
	var pe *ProjectsError
	if !errors.As(err, &pe) || !errors.Is(err, ErrNoToolchain) || len(pe.Projects) != 25 {
		t.Fatalf("several projects: %v", err)
	}
	msg := err.Error()
	for _, w := range []string{"p00 (node)", "p19 (node)", "25", "--project"} {
		if !strings.Contains(msg, w) {
			t.Fatalf("reason %q lacks %q", msg, w)
		}
	}
	if strings.Contains(msg, "p20") {
		t.Fatalf("reason names more than 20 projects: %q", msg)
	}
	if s := Summary(pe.Projects); !strings.Contains(s, "p00 (node)") || !strings.Contains(s, "25") {
		t.Fatalf("summary %q", s)
	}
	// Без подпроектов — прежняя причина.
	_, err = Resolve(context.Background(), tcRepo(t, []string{"main.c"}), nil)
	if errors.As(err, &pe) || !errors.Is(err, ErrNoToolchain) {
		t.Fatalf("no projects: %v", err)
	}
}

func TestPick(t *testing.T) {
	ps, err := Projects(context.Background(), tcRepo(t, []string{"web/package.json", "svc/api/go.mod"}), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	tc, err := Pick(ps, "svc/api")
	if err != nil || tc.Name != "go" || tc.Dir != "svc/api" {
		t.Fatalf("pick: %+v %v", tc, err)
	}
	if tc, err := Pick(ps, "./svc/api/"); err != nil || tc.Dir != "svc/api" {
		t.Fatalf("pick ./svc/api/: %+v %v", tc, err)
	}
	if _, err := Pick(ps, "other"); err == nil || !strings.Contains(err.Error(), "other") || !strings.Contains(err.Error(), "web (node)") {
		t.Fatalf("pick unknown: %v", err)
	}
}

// Спека project-toolchain «Тесты Rust в подпроекте» и «Тесты соседнего подпроекта».
func TestSubprojectIsTest(t *testing.T) {
	ps, err := Projects(context.Background(), tcRepo(t, []string{"core/Cargo.toml", "svc/api/go.mod"}), "")
	if err != nil {
		t.Fatal(err)
	}
	rust, _ := Pick(ps, "core")
	for _, p := range []string{"core/tests/a.rs", "tests/a.rs", "frontend/src/a.test.ts", "x/a_test.go"} {
		if !rust.IsTest(p) {
			t.Errorf("rust subproject: %s must be a test file", p)
		}
	}
	// benches/** — только от каталога подпроекта (шаблоны других наборов его не ловят).
	if !rust.IsTest("core/benches/b.rs") || rust.IsTest("other/benches/b.rs") {
		t.Error("rust subproject: benches are matched from the subproject directory only")
	}
	if rust.IsTest("core/src/lib.rs") || rust.IsTest("other/tests2/a.rs") {
		t.Error("rust subproject: source file counted as a test")
	}
	g, _ := Pick(ps, "svc/api")
	if !g.IsTest("frontend/src/a.test.ts") || !g.IsTest("svc/api/h_test.go") || g.IsTest("svc/api/h.go") {
		t.Error("go subproject: wrong test files")
	}
	// Корневой набор не меняется: тесты чужого набора не его.
	root, _ := Builtin("go")
	if root.IsTest("frontend/src/a.test.ts") {
		t.Error("root go toolchain must not freeze node tests")
	}
}
