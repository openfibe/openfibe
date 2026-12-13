package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Тесты change'а swarm-any-language: ключ toolchain (спеки stand-profiles,
// project-toolchain «Явный набор в конфиге», sandbox «Отслеживаемый конфиг»).

func TestToolchainRepoLayerReplacesWhole(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	rexWrite(t, filepath.Join(global, "profiles.yaml"),
		"toolchain:\n  name: custom\n  check: make test\n  tests: [\"**/*_spec.rb\"]\n  setup: bundle install\n")
	rexWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"), "toolchain:\n  name: node\n")
	cfg, err := Load(global, repo)
	if err != nil {
		t.Fatal(err)
	}
	tc := cfg.Toolchain
	if tc == nil || tc.Name != "node" || tc.Check != "" || tc.Setup != "" || len(tc.Tests) != 0 {
		t.Fatalf("toolchain = %+v, want only name node from the repo layer", tc)
	}
}

func TestToolchainGlobalOnly(t *testing.T) {
	global := t.TempDir()
	rexWrite(t, filepath.Join(global, "profiles.yaml"),
		"toolchain:\n  name: node\n  check: npm run test:unit\n  env: [\"CI=1\"]\n  test_hint: use vitest\n")
	cfg, err := Load(global, "")
	if err != nil {
		t.Fatal(err)
	}
	tc := cfg.Toolchain
	if tc == nil || tc.Check != "npm run test:unit" || !slices.Equal(tc.Env, []string{"CI=1"}) || tc.TestHint != "use vitest" {
		t.Fatalf("toolchain = %+v", tc)
	}
}

func TestToolchainNotSet(t *testing.T) {
	global := t.TempDir()
	rexWrite(t, filepath.Join(global, "profiles.yaml"), "gate_cmd: make\n")
	cfg, err := Load(global, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Toolchain != nil {
		t.Fatalf("toolchain = %+v, want nil", cfg.Toolchain)
	}
}

func TestToolchainConfigErrors(t *testing.T) {
	cases := []struct {
		name, body string
		want       []string
	}{
		{"custom without tests", "toolchain: {name: custom, check: make test}\n", []string{"toolchain.tests"}},
		{"custom without check", "toolchain: {name: custom, tests: [\"t/**\"]}\n", []string{"toolchain.check"}},
		{"unknown name", "toolchain: {name: ruby}\n", []string{"toolchain.name", "ruby", "go", "node", "python", "rust", "custom"}},
		{"empty name", "toolchain: {check: make}\n", []string{"toolchain.name"}},
		{"empty pattern", "toolchain: {name: node, tests: [\"\"]}\n", []string{"toolchain.tests"}},
		{"bad env", "toolchain: {name: node, env: [\"NOEQUALS\"]}\n", []string{"toolchain.env"}},
		{"absolute deps", "toolchain: {name: node, deps: [\"/abs\"]}\n", []string{"toolchain.deps"}},
		{"escaping deps", "toolchain: {name: node, deps: [\"../x\"]}\n", []string{"toolchain.deps"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			global := t.TempDir()
			rexWrite(t, filepath.Join(global, "profiles.yaml"), c.body)
			_, err := Load(global, "")
			if err == nil {
				t.Fatal("want error")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Fatalf("error %q does not name %q", err, w)
				}
			}
		})
	}
}

func TestToolchainCustomValid(t *testing.T) {
	global := t.TempDir()
	rexWrite(t, filepath.Join(global, "profiles.yaml"),
		"toolchain: {name: custom, check: make test, tests: [\"services/**/*_test.go\", \"web/**/*.test.ts\"]}\n")
	cfg, err := Load(global, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Toolchain.Check != "make test" || len(cfg.Toolchain.Tests) != 2 {
		t.Fatalf("toolchain = %+v", cfg.Toolchain)
	}
}

// Сценарии доверия дельты sandbox: setup и commands слоя репозитория — в RepoExec,
// check и tests — нет.
func TestToolchainRepoExec(t *testing.T) {
	cases := []struct {
		body string
		want []string
	}{
		{"toolchain: {name: node, setup: npm i, commands: [\"make\"]}\n", []string{"toolchain.commands", "toolchain.setup"}},
		{"toolchain: {name: custom, check: make test, tests: [\"t/**\"]}\n", []string{}},
		{"gate_cmd: make\n", []string{}},
	}
	for _, c := range cases {
		repo := t.TempDir()
		rexWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"), c.body)
		cfg, err := Load("", repo)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(cfg.RepoExec, c.want) {
			t.Fatalf("%q: RepoExec = %q, want %q", c.body, cfg.RepoExec, c.want)
		}
	}
	// Тот же набор в общем конфиге не попадает в RepoExec.
	global := t.TempDir()
	rexWrite(t, filepath.Join(global, "profiles.yaml"), "toolchain: {name: node, setup: npm i}\n")
	cfg, err := Load(global, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.RepoExec) != 0 {
		t.Fatalf("RepoExec = %q", cfg.RepoExec)
	}
}

// Шаблон, который не совпал бы ни с одним файлом, — ошибка загрузки, а не
// молча выключенная заморозка тестов.
func TestToolchainTestPatternShape(t *testing.T) {
	for _, p := range []string{"./tests/**", "/tests/**", "tests/", "a//b", " tests/**"} {
		global := t.TempDir()
		rexWrite(t, filepath.Join(global, "profiles.yaml"), "toolchain: {name: python, tests: [\""+p+"\"]}\n")
		if _, err := Load(global, ""); err == nil || !strings.Contains(err.Error(), "toolchain.tests") || !strings.Contains(err.Error(), "tests/**") {
			t.Fatalf("%q: err = %v", p, err)
		}
	}
	global := t.TempDir()
	rexWrite(t, filepath.Join(global, "profiles.yaml"), "toolchain: {name: python, tests: [\"tests/**\", \"*_check.py\"]}\n")
	if _, err := Load(global, ""); err != nil {
		t.Fatal(err)
	}
}
