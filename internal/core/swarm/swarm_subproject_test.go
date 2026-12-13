package swarm

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// swarm-subprojects: кандидат знает каталог подпроекта.
func TestFrozenTestsRuleSubproject(t *testing.T) {
	tc, _ := toolchain.Builtin("node")
	tc.Dir = "frontend"
	rule := FrozenTestsRuleFor(&tc)
	if !strings.HasPrefix(rule, "Project: the task belongs to the project in frontend/") || !strings.Contains(rule, "**/*.test.*") {
		t.Fatalf("rule %q", rule)
	}
	g, _ := toolchain.Builtin("go")
	if FrozenTestsRuleFor(&g) != frozenTestsRule {
		t.Fatal("root go rule changed")
	}
}
