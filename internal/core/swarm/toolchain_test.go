package swarm

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// swarm-execution «Правило называет тесты проекта».
func TestFrozenTestsRuleForToolchain(t *testing.T) {
	node, _ := toolchain.Builtin("node")
	rule := FrozenTestsRuleFor(&node)
	if !strings.Contains(rule, "**/*.test.*") || !strings.Contains(rule, "**/__tests__/**") || strings.Contains(rule, "_test.go") {
		t.Fatalf("rule: %s", rule)
	}
	g, _ := toolchain.Builtin("go")
	if FrozenTestsRuleFor(&g) != frozenTestsRule || FrozenTestsRuleFor(nil) != frozenTestsRule {
		t.Fatal("go rule changed")
	}
}
