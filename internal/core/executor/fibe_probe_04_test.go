package executor

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Локальная полоса с песочницей: «--setting-sources» с пустым значением стоит сразу после --bare и до списков инструментов.
func TestProbeLocalStandSettingSourcesFollowsBare(t *testing.T) {
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeTestOnly, ModeReadOnly} {
		req := esbxRequest(mode, sandbox.Host{})
		req.Profile = config.Profile{Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, BaseURL: "http://127.0.0.1:8004", Model: "m"}
		args, _ := e.buildInvocation(req)
		b := slices.Index(args, "--bare")
		if b < 0 || b+2 >= len(args) || args[b+1] != "--setting-sources" || args[b+2] != "" {
			t.Fatalf("%s: ждали --bare и пустой --setting-sources подряд: %q", mode, args)
		}
		if a := slices.Index(args, "--allowedTools"); a >= 0 && a < b {
			t.Fatalf("%s: --bare после списка инструментов: %q", mode, args)
		}
	}
}
