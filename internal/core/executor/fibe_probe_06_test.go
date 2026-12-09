package executor

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Локальная полоса в песочнице: значение "user" нигде не встречается, флаг один и значение пустое.
func TestProbeLocalStandNoUserSource(t *testing.T) {
	e := NewCLIExecutor("")
	req := esbxRequest(ModeImplement, sandbox.Host{})
	req.Profile = config.Profile{Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, BaseURL: "http://127.0.0.1:8004", Model: "m"}
	args, _ := e.buildInvocation(req)
	if slices.Contains(args, "user") {
		t.Fatalf("user в аргументах: %q", args)
	}
	n := slices.Index(args, "--setting-sources")
	if n < 0 || n+1 >= len(args) || args[n+1] != "" {
		t.Fatalf("нужен пустой --setting-sources: %q", args)
	}
}
