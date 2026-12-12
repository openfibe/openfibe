package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
)

// add-gui 3.0: fibe bench compare называет отличия параметров режима в stderr
// и сравнивает дальше; stdout с --json остаётся чистым JSON.
func TestBenchCompareModeWarning(t *testing.T) {
	withMode := func(n int) string {
		p := bcliBaseline(t, run.SliderBalanced, 1)
		res, err := bench.ReadResult(p)
		if err != nil {
			t.Fatal(err)
		}
		res.Mode = &config.Mode{Name: "balanced", Local: "s", Paid: "p", Candidates: n, MaxPaidCalls: 5, Probes: "always"}
		out := filepath.Join(t.TempDir(), "m.json")
		if err := bench.WriteResult(out, res); err != nil {
			t.Fatal(err)
		}
		return out
	}
	a, b := withMode(3), withMode(2)
	code, stdout, stderr := bcliRun(t, benchDeps{}, "compare", a, b, "--json")
	if code != 0 || !strings.Contains(stderr, "warning: mode parameter candidates differs: baseline 3, current 2") {
		t.Fatalf("код %d, stderr %q", code, stderr)
	}
	var c bench.Comparison
	if err := json.Unmarshal([]byte(stdout), &c); err != nil || len(c.Warnings) != 1 {
		t.Fatalf("stdout: %s %v", stdout, err)
	}
	// Старый файл без параметров — без предупреждений.
	if _, _, stderr := bcliRun(t, benchDeps{}, "compare", bcliBaseline(t, run.SliderBalanced, 1), b); strings.Contains(stderr, "warning") {
		t.Fatalf("старый файл: %q", stderr)
	}
}
