package planner_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/planner"
)

func prbWrite(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, c := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func prbPlan(pkgs ...string) planner.Plan {
	return planner.Plan{Class: "feature", Workflow: planner.WorkflowBestOfN, GateMode: "red_green", Pkgs: pkgs, Task: "t"}
}

// Зонд: рекурсивный пакет `/...` пропускает .git, .fibe, vendor, testdata.
func TestProbeRecursivePkgSkipsServiceDirs(t *testing.T) {
	dir := t.TempDir()
	prbWrite(t, dir, map[string]string{
		"onlyskip/.git/x.go":        "package x\n",
		"onlyskip/.fibe/x.go":       "package x\n",
		"onlyskip/vendor/v/x.go":    "package x\n",
		"onlyskip/testdata/x.go":    "package x\n",
		"good/a/b/c.go":             "package c\n",
		"mixed/testdata/skip.go":    "package x\n",
		"mixed/real/real.go":        "package real\n",
		"direct/only_subdir/s/s.go": "package s\n",
	})
	errs := planner.Validate(prbPlan("./onlyskip/..."), dir)
	if len(errs) == 0 {
		t.Fatalf("./onlyskip/... содержит .go только в служебных каталогах — ожидалась ошибка")
	}
	if !strings.Contains(errs[0].Error(), `"./onlyskip/..."`) {
		t.Fatalf("ошибка должна называть пакет через %%q: %v", errs[0])
	}
	for _, ok := range []string{"./good/...", "./mixed/...", "./..."} {
		if errs := planner.Validate(prbPlan(ok), dir); len(errs) != 0 {
			t.Fatalf("%s должен быть валиден: %v", ok, errs)
		}
	}
	// без суффикса — .go должен лежать прямо в каталоге
	if errs := planner.Validate(prbPlan("./direct/only_subdir"), dir); len(errs) == 0 {
		t.Fatalf("без /... вложенные каталоги не считаются")
	}
}

// Зонд: недопустимые формы пакетов.
func TestProbeInvalidPkgForms(t *testing.T) {
	dir := t.TempDir()
	prbWrite(t, dir, map[string]string{"a/a.go": "package a\n", "a b/x.go": "package x\n", "main.go": "package main\n"})
	bad := []string{
		"a", "/abs", "../a", "./a/../a", "./..", "./a/..", "./a;ls", "./a&&b", "./a|b", "./a$x",
		"./a`x`", "./a'b", `./a"b`, "./a>b", "./a<b", "./a b", "./nope",
	}
	for _, p := range bad {
		if errs := planner.Validate(prbPlan(p), dir); len(errs) == 0 {
			t.Errorf("пакет %q должен быть отвергнут", p)
		}
	}
	if errs := planner.Validate(prbPlan("./..."), dir); len(errs) != 0 {
		t.Errorf("./... при наличии .go: %v", errs)
	}
}
