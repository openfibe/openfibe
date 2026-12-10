package executor

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Зонд: платные профили иных видов не получают env в --settings и не теряют переменные пользователя.
func TestProbe08PaidKindsUntouched(t *testing.T) {
	t.Setenv("CLAUDE_CODE_USE_VERTEX", "1")
	t.Setenv("ANTHROPIC_BASE_URL", "http://proxy.example")
	for _, kind := range []config.Kind{config.KindClaudeSub, config.KindAPI} {
		req := esbxRequest(ModeReadOnly, nil)
		req.Profile.Kind = kind
		args, env := NewCLIExecutor("").buildInvocation(req)
		if slices.Contains(args, "--settings") && ssetParse(t, args)["env"] != nil {
			t.Errorf("%s: лишний env в --settings: %q", kind, args)
		}
		if v, _ := ssetLast(env, "CLAUDE_CODE_USE_VERTEX"); v != "1" {
			t.Errorf("%s: CLAUDE_CODE_USE_VERTEX = %q", kind, v)
		}
		if v, _ := ssetLast(env, "ANTHROPIC_BASE_URL"); v != "http://proxy.example" {
			t.Errorf("%s: ANTHROPIC_BASE_URL = %q", kind, v)
		}
	}
}
