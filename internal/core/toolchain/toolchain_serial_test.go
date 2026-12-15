package toolchain

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Change swarm-unknown-toolchain 1.1/1.2: serial из ключа toolchain доходит до набора
// (спека project-toolchain «Кандидаты по одному»: у custom и у встроенных наборов).
func TestResolveCarriesSerialFromConfig(t *testing.T) {
	ctx := context.Background()
	repo := tcRepo(t, []string{"go.mod"})
	for _, c := range []config.ToolchainConfig{
		{Name: "go", Serial: true},
		{Name: "custom", Check: "make check", Tests: []string{"src/test/**"}, Serial: true},
	} {
		tc, err := Resolve(ctx, repo, &config.Config{Toolchain: &c})
		if err != nil || !tc.Serial {
			t.Fatalf("%s: serial = %v, err = %v", c.Name, tc.Serial, err)
		}
	}
	tc, err := Resolve(ctx, repo, &config.Config{Toolchain: &config.ToolchainConfig{Name: "go"}})
	if err != nil || tc.Serial {
		t.Fatalf("serial must be off by default: %v %v", tc.Serial, err)
	}
	tc, err = Resolve(ctx, repo, nil)
	if err != nil || tc.Serial {
		t.Fatalf("manifest toolchain must not be serial: %v %v", tc.Serial, err)
	}
}
