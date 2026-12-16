package executor

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

type namedExec struct {
	name  string
	calls int
}

func (n *namedExec) Run(_ context.Context, _ ExecRequest) (ExecResult, error) {
	n.calls++
	return ExecResult{ResultText: n.name}, nil
}

func TestDispatchByProfile(t *testing.T) {
	cli, nat := &namedExec{name: "cli"}, &namedExec{name: "native"}
	d := Dispatch{CLI: cli, Native: nat, Codex: &namedExec{name: "codex"}}
	cases := []struct {
		kind     config.Kind
		executor string
		want     string
	}{
		{config.KindLocalStand, "native", "native"},
		{config.KindLocalStand, "", "native"},
		{config.KindLocalStand, "cli", "cli"},
		{config.KindClaudeSub, "", "cli"},
		{config.KindCodexSub, "", "codex"},
	}
	for _, c := range cases {
		res, err := d.Run(context.Background(), ExecRequest{Profile: config.Profile{Kind: c.kind, Executor: c.executor}})
		if err != nil {
			t.Fatalf("executor %q: %v", c.executor, err)
		}
		if res.ResultText != c.want {
			t.Fatalf("%s, executor %q ушёл в %q, ожидался %q", c.kind, c.executor, res.ResultText, c.want)
		}
	}
	if cli.calls != 2 || nat.calls != 2 {
		t.Fatalf("вызовы: cli %d, native %d", cli.calls, nat.calls)
	}
}

func TestDispatchMissingExecutor(t *testing.T) {
	d := Dispatch{CLI: &namedExec{name: "cli"}}
	if _, err := d.Run(context.Background(), ExecRequest{Profile: config.Profile{Executor: "native"}}); err == nil {
		t.Fatal("native не подключён: ожидалась ошибка")
	}
	// Без исполнителя codex профиль не уходит в claude.
	d = Dispatch{CLI: &namedExec{name: "cli"}, Native: &namedExec{name: "native"}}
	if _, err := d.Run(context.Background(), ExecRequest{Profile: config.Profile{Kind: config.KindCodexSub}}); err == nil {
		t.Fatal("codex не подключён: ожидалась ошибка")
	}
	d = Dispatch{Native: &namedExec{name: "native"}}
	if _, err := d.Run(context.Background(), ExecRequest{}); err == nil {
		t.Fatal("cli не подключён: ожидалась ошибка")
	}
}
