package run_test

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Зонд: RunTask — ранние отказы на английском, с точными текстами.
func TestProbeRunTaskEarlyErrorsEnglish(t *testing.T) {
	e := run.NewEngine(nil, nil)
	cases := []struct {
		name string
		spec run.RunSpec
		want string
	}{
		{"executor", run.RunSpec{ExecutorOverride: "bogus", RepoRoot: "/r", TaskPrompt: "x"}, `fibe run: unknown executor "bogus"`},
		{"repo", run.RunSpec{TaskPrompt: "x"}, "RepoRoot is required"},
		{"empty", run.RunSpec{RepoRoot: "/r", TaskPrompt: "  \n"}, "task text (--spec) is empty"},
	}
	for _, c := range cases {
		_, err := e.RunTask(context.Background(), c.spec)
		if err == nil || err.Error() != c.want {
			t.Fatalf("%s: err = %v, ожидали %q", c.name, err, c.want)
		}
	}
}
