package bench_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
)

func TestProbe05CompareEnglishMessages(t *testing.T) {
	if err := bench.CheckSlider(nil, "x"); err == nil || err.Error() != "baseline is missing" {
		t.Fatalf("CheckSlider nil: %v", err)
	}
	if err := bench.CheckSlider(&bench.Result{Slider: "a"}, "b"); err == nil || err.Error() != `slider differs: baseline "a", run "b"` {
		t.Fatalf("CheckSlider: %v", err)
	}
	if _, err := bench.Compare(nil, nil); err == nil || err.Error() != "baseline and current result are required" {
		t.Fatalf("Compare nil: %v", err)
	}
	_, err := bench.Compare(&bench.Result{Slider: "a"}, &bench.Result{Slider: "b"})
	if err == nil || err.Error() != `slider differs: baseline "a", current "b"` {
		t.Fatalf("Compare slider: %v", err)
	}
	_, err = bench.Compare(&bench.Result{Slider: "a"}, &bench.Result{Slider: "a"})
	if err == nil || err.Error() != "no common tasks" {
		t.Fatalf("Compare empty: %v", err)
	}
}

func TestProbe05CompareRules(t *testing.T) {
	r := &bench.Result{Slider: "a", Tasks: []bench.TaskResult{{ID: "t"}}}
	c, err := bench.Compare(r, r)
	if err != nil {
		t.Fatal(err)
	}
	var rules []string
	for _, ch := range c.Checks {
		rules = append(rules, ch.Rule)
	}
	want := []string{
		"not below the baseline", "not below the baseline", "not below the baseline", "not below the baseline",
		"not above the baseline × 1.25", "not above the baseline",
	}
	if strings.Join(rules, "|") != strings.Join(want, "|") {
		t.Fatalf("rules %q, want %q", rules, want)
	}
}
