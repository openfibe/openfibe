package executor

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Замороженные тесты change'а sandbox-repo-trust: источники настроек claude (design §4).

// settingSources возвращает значение --setting-sources; флаг обязан встретиться один раз
// и до списков инструментов (всё после них claude читает как имена инструментов).
func settingSources(t *testing.T, args []string) string {
	t.Helper()
	i := slices.Index(args, "--setting-sources")
	if i < 0 || i+1 >= len(args) || slices.Contains(args[i+1:], "--setting-sources") {
		t.Fatalf("--setting-sources должен быть ровно один и со значением: %q", args)
	}
	if a := slices.Index(args, "--allowedTools"); a >= 0 && a < i {
		t.Fatalf("--setting-sources после списка инструментов: %q", args)
	}
	return args[i+1]
}

func TestCLISettingSources(t *testing.T) {
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeTestOnly, ModeReadOnly} {
		plain := esbxRequest(mode, nil)
		ignore := plain
		ignore.IgnoreRepoSettings = true
		for _, tc := range []struct {
			name string
			req  ExecRequest
			want string
		}{
			{"без песочницы", plain, "project,local"},
			{"песочница", esbxRequest(mode, sandbox.Host{}), ""},
			{"IgnoreRepoSettings", ignore, ""},
		} {
			args, _ := e.buildInvocation(tc.req)
			if got := settingSources(t, args); got != tc.want {
				t.Errorf("%s, %s: --setting-sources = %q, ожидали %q", mode, tc.name, got, tc.want)
			}
		}
	}
}

// Локальная полоса идёт с --bare и источников не задаёт, с песочницей и без неё.
func TestCLILocalStandKeepsBare(t *testing.T) {
	e := NewCLIExecutor("")
	req := esbxRequest(ModeImplement, sandbox.Host{})
	req.Profile = config.Profile{Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, BaseURL: "http://127.0.0.1:8004", Model: "m"}
	req.IgnoreRepoSettings = true
	args, _ := e.buildInvocation(req)
	if !slices.Contains(args, "--bare") || slices.Contains(args, "--setting-sources") {
		t.Fatalf("локальная полоса: %q", args)
	}
}
