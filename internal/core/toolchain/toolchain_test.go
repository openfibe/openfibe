package toolchain

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

func TestIsTestPatterns(t *testing.T) {
	cases := []struct {
		tests []string
		path  string
		want  bool
	}{
		// Спека project-toolchain «Тестовые файлы по шаблону».
		{[]string{"**/*.test.*"}, "src/a/sum.test.ts", true},
		{[]string{"**/*.test.*"}, "src/a/sum.ts", false},
		{[]string{"**/*.test.*"}, "sum.test.js", true},
		{[]string{"**/__tests__/**"}, "src/__tests__/a/b.js", true},
		{[]string{"**/__tests__/**"}, "src/__tests__x/b.js", false},
		{[]string{"tests/**"}, "tests/it.rs", true},
		{[]string{"tests/**"}, "src/tests/it.rs", false},
		{[]string{"services/**/*_test.go"}, "services/a/b/x_test.go", true},
		{[]string{"services/**/*_test.go"}, "services/x_test.go", true},
		{[]string{"services/**/*_test.go"}, "web/x_test.go", false},
		// Шаблон без '/' — в любом каталоге.
		{[]string{"*.test.*"}, "a/b/c.test.ts", true},
		{[]string{"*.test.*"}, "c.test.ts", true},
		{[]string{"a/*.py"}, "a/b/c.py", false},
	}
	for _, c := range cases {
		tc := Toolchain{Tests: c.tests}
		if got := tc.IsTest(c.path); got != c.want {
			t.Errorf("IsTest(%q, %q) = %v, want %v", c.tests, c.path, got, c.want)
		}
	}
}

// Набор go повторяет прежнее правило: суффикс _test.go или сегмент testdata.
func TestGoIsTestMatchesOldRule(t *testing.T) {
	old := func(s string) bool {
		return strings.HasSuffix(s, "_test.go") || strings.Contains("/"+s+"/", "/testdata/")
	}
	g, _ := Builtin("go")
	for _, p := range []string{"a_test.go", "x/a_test.go", "_test.go", "a.go", "testdata", "testdata/x", "a/testdata/b/c",
		"a/testdatax/b", "xtestdata/a", "a/b_test.go.orig", "a/b_test.gox", "x/testdata"} {
		if g.IsTest(p) != old(p) {
			t.Errorf("go IsTest(%q) = %v, old rule %v", p, g.IsTest(p), old(p))
		}
	}
}

func TestBuiltins(t *testing.T) {
	g, ok := Builtin("go")
	if !ok || g.Check != "go build ./... && go vet ./... && go test -count=1 ./..." || !g.Probes || !g.GoSyntax {
		t.Fatalf("go = %+v", g)
	}
	n, _ := Builtin("node")
	if n.Check != "npm test" || !slices.Equal(n.Deps, []string{"node_modules"}) || n.Probes || n.GoSyntax ||
		!slices.Contains(n.Env, "npm_config_offline=true") || !slices.Equal(n.Commands, []string{"npm test", "npm run", "npx"}) {
		t.Fatalf("node = %+v", n)
	}
	p, _ := Builtin("python")
	if p.Check != "python -m pytest -q" || !slices.Contains(p.Env, "PIP_NO_INDEX=1") || !p.IsTest("tests/x.py") || !p.IsTest("a/conftest.py") {
		t.Fatalf("python = %+v", p)
	}
	r, _ := Builtin("rust")
	if r.Check != "cargo test" || r.Setup != "cargo fetch" || len(r.Deps) != 0 || !slices.Contains(r.Env, "CARGO_NET_OFFLINE=true") {
		t.Fatalf("rust = %+v", r)
	}
	if _, ok := Builtin("custom"); ok {
		t.Fatal("custom is not a builtin")
	}
	for _, name := range []string{"go", "node", "python", "rust"} {
		b, _ := Builtin(name)
		if b.TestHint == "" || b.Name != name {
			t.Fatalf("%s: %+v", name, b)
		}
	}
}

// tcRepo — git-репозиторий с закоммиченными files и неотслеживаемыми extra.
func tcRepo(t *testing.T, files []string, extra ...string) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	for _, f := range append(slices.Clone(files), "README") {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-q", "-m", "init")
	for _, f := range extra {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestResolveByManifest(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		files  []string
		name   string
		source string
		check  string
	}{
		{[]string{"go.mod"}, "go", "manifest go.mod", "go build ./... && go vet ./... && go test -count=1 ./..."},
		{[]string{"package.json"}, "node", "manifest package.json", "npm test"},
		{[]string{"pyproject.toml"}, "python", "manifest pyproject.toml", "python -m pytest -q"},
		{[]string{"setup.py", "pytest.ini"}, "python", "manifest pytest.ini, setup.py", "python -m pytest -q"},
		{[]string{"Cargo.toml"}, "rust", "manifest Cargo.toml", "cargo test"},
		// Манифест в подкаталоге не в счёт.
		{[]string{"go.mod", "web/package.json"}, "go", "manifest go.mod", "go build ./... && go vet ./... && go test -count=1 ./..."},
	}
	for _, c := range cases {
		tc, err := Resolve(ctx, tcRepo(t, c.files), nil)
		if err != nil {
			t.Fatalf("%v: %v", c.files, err)
		}
		if tc.Name != c.name || tc.Source != c.source || tc.Check != c.check {
			t.Fatalf("%v: got %+v", c.files, tc)
		}
	}
}

func TestResolveNodeSetupByLockfile(t *testing.T) {
	ctx := context.Background()
	tc, err := Resolve(ctx, tcRepo(t, []string{"package.json", "package-lock.json"}), nil)
	if err != nil || tc.Setup != "npm ci --no-audit --no-fund" {
		t.Fatalf("with lock: %+v %v", tc, err)
	}
	// Lock-файл не в git — npm install.
	tc, err = Resolve(ctx, tcRepo(t, []string{"package.json"}, "package-lock.json"), nil)
	if err != nil || tc.Setup != "npm install --no-audit --no-fund" {
		t.Fatalf("without lock: %+v %v", tc, err)
	}
}

func TestResolveNoToolchain(t *testing.T) {
	ctx := context.Background()
	// Нет манифестов.
	_, err := Resolve(ctx, tcRepo(t, []string{"main.c"}), nil)
	if !errors.Is(err, ErrNoToolchain) || !strings.Contains(err.Error(), "toolchain") {
		t.Fatalf("no manifests: %v", err)
	}
	// Два манифеста: причина называет оба и ключ.
	_, err = Resolve(ctx, tcRepo(t, []string{"go.mod", "package.json"}), nil)
	if !errors.Is(err, ErrNoToolchain) {
		t.Fatalf("two manifests: %v", err)
	}
	for _, w := range []string{"go.mod", "package.json", "toolchain: {name: go}"} {
		if !strings.Contains(err.Error(), w) {
			t.Fatalf("reason %q lacks %q", err, w)
		}
	}
	// Манифест не в git.
	_, err = Resolve(ctx, tcRepo(t, nil, "package.json"), nil)
	if !errors.Is(err, ErrNoToolchain) {
		t.Fatalf("untracked manifest: %v", err)
	}
}

func TestResolveFromConfig(t *testing.T) {
	ctx := context.Background()
	repo := tcRepo(t, []string{"go.mod", "package.json"})
	// Явный набор снимает «два манифеста».
	tc, err := Resolve(ctx, repo, &config.Config{Toolchain: &config.ToolchainConfig{Name: "go"}})
	if err != nil || tc.Name != "go" || tc.Source != "config" || !tc.Probes {
		t.Fatalf("explicit go: %+v %v", tc, err)
	}
	// Переопределение поля встроенного набора.
	tc, err = Resolve(ctx, repo, &config.Config{Toolchain: &config.ToolchainConfig{Name: "node", Check: "npm run test:unit"}})
	if err != nil || tc.Check != "npm run test:unit" || tc.Setup != "npm install --no-audit --no-fund" ||
		!slices.Equal(tc.Deps, []string{"node_modules"}) || !tc.IsTest("a/b.test.ts") {
		t.Fatalf("node override: %+v %v", tc, err)
	}
	// custom для монорепозитория.
	tc, err = Resolve(ctx, repo, &config.Config{Toolchain: &config.ToolchainConfig{Name: "custom", Check: "make test",
		Tests: []string{"services/**/*_test.go", "web/**/*.test.ts"}}})
	if err != nil || tc.Check != "make test" || tc.Probes || tc.GoSyntax || !tc.IsTest("web/a/x.test.ts") ||
		!tc.IsTest("services/x_test.go") || tc.IsTest("x_test.go") || tc.Setup != "" {
		t.Fatalf("custom: %+v %v", tc, err)
	}
	// Без манифестов, но с явным набором — набор есть.
	tc, err = Resolve(ctx, tcRepo(t, nil), &config.Config{Toolchain: &config.ToolchainConfig{Name: "python"}})
	if err != nil || tc.Name != "python" {
		t.Fatalf("explicit python: %+v %v", tc, err)
	}
}

func TestDescribe(t *testing.T) {
	tc := Toolchain{Name: "node", Source: "manifest package.json"}
	if got := tc.Describe(); got != "node (manifest package.json)" {
		t.Fatalf("Describe = %q", got)
	}
}

// Шаблон без ** не совпадает с путями глубже себя.
func TestIsTestNoDeeperMatch(t *testing.T) {
	cases := []struct {
		pat, path string
		want      bool
	}{
		{"tests/*.py", "tests/a.py", true},
		{"tests/*.py", "tests/sub/a.py", false},
		{"e2e/main", "e2e/main/x", false},
		{"**/fixtures/*.json", "a/fixtures/b/c.json", false},
	}
	for _, c := range cases {
		if got := (Toolchain{Tests: []string{c.pat}}).IsTest(c.path); got != c.want {
			t.Errorf("IsTest(%q, %q) = %v, want %v", c.pat, c.path, got, c.want)
		}
	}
}
