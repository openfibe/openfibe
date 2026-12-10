package executor

import (
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Пустое значение — отдельный аргумент, а не «--setting-sources=»; disableAllHooks не добавляется.
func TestProbeSettingSourcesEmptyIsSeparateArg(t *testing.T) {
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeTestOnly, ModeReadOnly} {
		args, _ := e.buildInvocation(esbxRequest(mode, sandbox.Host{}))
		i := slices.Index(args, "--setting-sources")
		if i < 0 || i+1 >= len(args) || args[i+1] != "" {
			t.Fatalf("%s: ожидали отдельный пустой аргумент после --setting-sources: %q", mode, args)
		}
		for _, a := range args {
			if strings.HasPrefix(a, "--setting-sources=") || strings.Contains(a, "disableAllHooks") {
				t.Fatalf("%s: лишний аргумент %q", mode, a)
			}
		}
		if i+2 < len(args) && args[i+2] == "" {
			t.Fatalf("%s: лишний пустой аргумент: %q", mode, args)
		}
	}
}

// Без песочницы и без IgnoreRepoSettings значение ровно project,local, одним аргументом.
func TestProbeSettingSourcesDefault(t *testing.T) {
	e := NewCLIExecutor("")
	args, _ := e.buildInvocation(esbxRequest(ModeImplement, nil))
	i := slices.Index(args, "--setting-sources")
	if i < 0 || i+1 >= len(args) || args[i+1] != "project,local" {
		t.Fatalf("args: %q", args)
	}
	if slices.Contains(args, "disableAllHooks") {
		t.Fatalf("disableAllHooks не нужен: %q", args)
	}
}
