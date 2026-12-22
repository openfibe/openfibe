package executor

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

func TestEffortCLI(t *testing.T) {
	for _, level := range []string{"", "high"} {
		args, _ := NewCLIExecutor("").buildInvocation(ExecRequest{Profile: config.Profile{Kind: config.KindClaudeSub, Effort: level}, WorkDir: t.TempDir()})
		i := slices.Index(args, "--effort")
		if (level == "") != (i < 0) || i >= 0 && args[i+1] != level {
			t.Fatal(args)
		}
	}
}
