package executor

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Песочница и IgnoreRepoSettings вместе — флаг один; платная полоса с песочницей по-прежнему даёт пустое значение.
func TestProbeSettingSourcesBothTogether(t *testing.T) {
	e := NewCLIExecutor("")
	local := esbxRequest(ModeImplement, sandbox.Host{})
	local.IgnoreRepoSettings = true
	local.Profile = config.Profile{Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, BaseURL: "http://127.0.0.1:8004", Model: "m"}
	args, _ := e.buildInvocation(local)
	n := 0
	for _, a := range args {
		if a == "--setting-sources" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("флагов %d, ждали 1: %q", n, args)
	}
	if i := slices.Index(args, "--setting-sources"); args[i+1] != "user" {
		t.Fatalf("значение %q, ждали user", args[i+1])
	}

	paid := esbxRequest(ModeImplement, sandbox.Host{})
	args, _ = e.buildInvocation(paid)
	if i := slices.Index(args, "--setting-sources"); i < 0 || args[i+1] != "" {
		t.Fatalf("платная полоса не должна меняться: %q", args)
	}
	if slices.Contains(args, "--bare") {
		t.Fatalf("платная полоса без --bare: %q", args)
	}
}
