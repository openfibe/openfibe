package planner_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/planner"
)

var cyr = regexp.MustCompile(`[\x{0400}-\x{04FF}]`)

func TestProbeParseErrorsEnglish(t *testing.T) {
	cases := []struct {
		name string
		res  executor.ExecResult
		want string
	}{
		{"empty", executor.ExecResult{}, "planner returned an empty response"},
		{"badtext", executor.ExecResult{ResultText: "not json"}, "parse text planner response: "},
		{"badstruct", executor.ExecResult{StructuredOutput: []byte("{")}, "parse structured planner response: "},
	}
	for _, c := range cases {
		_, err := planner.Parse(c.res)
		if err == nil {
			t.Fatalf("%s: expected error", c.name)
		}
		if !strings.Contains(err.Error(), c.want) || cyr.MatchString(err.Error()) {
			t.Errorf("%s: got %q, want %q", c.name, err.Error(), c.want)
		}
	}
}

func TestProbeValidateErrorsEnglish(t *testing.T) {
	dir := t.TempDir()
	p := planner.Plan{Workflow: "fanout", GateMode: "x", Pkgs: []string{"nodots", "./a/../b", "./gone"}, GateCmd: "make"}
	errs := planner.Validate(p, dir)
	joined := ""
	for _, e := range errs {
		joined += e.Error() + "\n"
	}
	for _, w := range []string{
		"class: task class is required",
		`workflow: node "fanout" is not supported in this version (supported: best_of_n)`,
		`gate_mode: expected red_green or regression, got "x"`,
		"gate: set either pkgs or gate_cmd, not both",
		"package must start with ./",
		"package must not contain a .. segment",
		"package directory not found in the repository",
		"task: swarm task text is empty",
	} {
		if !strings.Contains(joined, w) {
			t.Errorf("missing %q in:\n%s", w, joined)
		}
	}
	if cyr.MatchString(joined) {
		t.Errorf("Cyrillic left:\n%s", joined)
	}
	errs = planner.Validate(planner.Plan{Class: "bugfix", Workflow: "nope", GateMode: "regression"}, dir)
	joined = ""
	for _, e := range errs {
		joined += e.Error() + "\n"
	}
	for _, w := range []string{`workflow: unknown node "nope"`, "gate: pkgs or gate_cmd is required"} {
		if !strings.Contains(joined, w) {
			t.Errorf("missing %q in:\n%s", w, joined)
		}
	}
}
