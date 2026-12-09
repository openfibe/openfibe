package main

import (
	"bytes"
	"strings"
	"testing"
)

// Проба: ошибки аргументов команд report/skills/bench compare/plan/do — по-английски.
func TestProbe18ArgErrorsEnglish(t *testing.T) {
	cases := []struct {
		name string
		run  func(o, e *bytes.Buffer) int
		want string
	}{
		{"report extra", func(o, e *bytes.Buffer) int { return cmdReport([]string{"x"}, o, e) }, "fibe report: extra arguments: x"},
		{"report all+repo", func(o, e *bytes.Buffer) int { return cmdReport([]string{"--all", "--repo", "."}, o, e) }, "fibe report: --all cannot be combined with --repo"},
		{"skills extra", func(o, e *bytes.Buffer) int { return cmdSkills([]string{"x", "y"}, o, e) }, "fibe skills: extra arguments: x y"},
		{"compare usage", func(o, e *bytes.Buffer) int { return benchCompare([]string{"a.json"}, o, e) }, "Usage: fibe bench compare <baseline.json> <current.json> [--json]"},
		{"compare extra", func(o, e *bytes.Buffer) int { return benchCompare([]string{"a", "b", "c"}, o, e) }, "fibe bench compare: extra arguments: c"},
		{"plan help", func(o, e *bytes.Buffer) int { cmdPlan([]string{"-h"}, o, e); return 2 }, "task identifier (default t-<timestamp>)"},
		{"do plan+text", func(o, e *bytes.Buffer) int { return cmdDo([]string{"--plan", "p.json", "text"}, o, e) }, "fibe do: --plan cannot be combined with the task text or --spec"},
		{"do neg gate", func(o, e *bytes.Buffer) int { return cmdDo([]string{"--gate-timeout", "-1", "t"}, o, e) }, "fibe do: --gate-timeout must not be negative: -1"},
	}
	for _, c := range cases {
		var o, e bytes.Buffer
		code := c.run(&o, &e)
		if code == 0 {
			t.Errorf("%s: код 0", c.name)
		}
		if !strings.Contains(e.String()+o.String(), c.want) {
			t.Errorf("%s: нет %q в %q", c.name, c.want, e.String()+o.String())
		}
	}
}
