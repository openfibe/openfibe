package executor

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// TestDispatchAPIRoute: профиль kind api всегда идёт в Native,
// даже при пустом Profile.Executor; CLI не запускается (сценарий «Маршрут профиля API»).
func TestDispatchAPIRoute(t *testing.T) {
	cli, nat := &namedExec{name: "cli"}, &namedExec{name: "native"}
	d := Dispatch{CLI: cli, Native: nat}
	res, err := d.Run(context.Background(), ExecRequest{Profile: config.Profile{Kind: config.KindAPI}})
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if res.ResultText != "native" {
		t.Fatalf("запрос ушёл в %q, ожидался native", res.ResultText)
	}
	if cli.calls != 0 {
		t.Fatalf("cli вызван %d раз", cli.calls)
	}
}
