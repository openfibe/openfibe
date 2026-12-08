package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
	"github.com/openfibe/openfibe/internal/core/run"
)

// add-fibe-bench (ревью 7b9e909): --json у fibe bench compare в любом месте.

func TestBenchCompareJSONAfterFiles(t *testing.T) {
	a := bcliBaseline(t, run.SliderBalanced, 2)
	b := bcliBaseline(t, run.SliderBalanced, 1)
	for _, args := range [][]string{
		{"compare", a, b, "--json"},
		{"compare", "--json", a, b},
		{"compare", a, "--json", b},
	} {
		code, stdout, stderr := bcliRun(t, benchDeps{}, args...)
		if code != 4 {
			t.Fatalf("%v: код %d, stderr %q", args[1:], code, stderr)
		}
		var c bench.Comparison
		if err := json.Unmarshal([]byte(stdout), &c); err != nil || c.OK || len(c.Checks) == 0 {
			t.Fatalf("%v: не JSON сравнения: %v\n%s", args[1:], err, stdout)
		}
	}
}

func TestBenchCompareExtraArgs(t *testing.T) {
	a := bcliBaseline(t, run.SliderBalanced, 1)
	code, _, stderr := bcliRun(t, benchDeps{}, "compare", a, a, "lishniy")
	if code != 2 || !strings.Contains(stderr, "lishniy") {
		t.Fatalf("лишний аргумент compare: код %d, stderr %q", code, stderr)
	}
}
