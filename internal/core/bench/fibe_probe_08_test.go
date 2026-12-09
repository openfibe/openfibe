package bench

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Ошибка-отмена (в том числе обёрнутая) получает текст прерывания;
// посторонняя ошибка при отмене сохраняет свой текст.
func TestProbeInterruptedErrorText(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"отмена", context.Canceled, "run interrupted: context canceled"},
		{"обёрнутая отмена", fmt.Errorf("git add of task snapshot: %w", context.Canceled), "run interrupted: context canceled"},
		{"чужая ошибка", errors.New("RED was not confirmed"), "RED was not confirmed"},
		{"нет ошибки", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src, base, commit := brunSource(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			stub := &brunStub{fn: func(context.Context, run.RunSpec) (*run.RunReport, error) {
				cancel()
				return nil, c.err
			}}
			res, err := Run(ctx, stub, brunTasks(base, commit, "t1", "t2"), brunOpts(t, src))
			if err != nil {
				t.Fatal(err)
			}
			if !res.Interrupted || len(res.Tasks) != 1 {
				t.Fatalf("результат: %+v", res)
			}
			if got := res.Tasks[0].Error; got != c.want {
				t.Fatalf("Error = %q, ожидалось %q", got, c.want)
			}
		})
	}
}
