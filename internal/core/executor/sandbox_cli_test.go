package executor

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox: список инструментов исполнителя cli в режиме песочницы (design §8).

// esbxTools делит аргументы на разрешённые и запрещённые инструменты.
func esbxTools(t *testing.T, args []string) (allowed, denied []string) {
	t.Helper()
	a := slices.Index(args, "--allowedTools")
	d := slices.Index(args, "--disallowedTools")
	if a < 0 || d < 0 || d < a {
		t.Fatalf("нет списков инструментов: %v", args)
	}
	return args[a+1 : d], args[d+1:]
}

func esbxRequest(mode Mode, env sandbox.Env) ExecRequest {
	return ExecRequest{
		WorkDir: "/w",
		Prompt:  "задача",
		Profile: config.Profile{Name: "claude-sonnet", Kind: config.KindClaudeSub, Family: "claude", Lane: config.LanePaid, Model: "sonnet"},
		Mode:    mode,
		Sandbox: env,
	}
}

func TestCLISandboxDropsCodeExecutionTools(t *testing.T) {
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeTestOnly} {
		args, _ := e.buildInvocation(esbxRequest(mode, sandbox.Host{}))
		allowed, denied := esbxTools(t, args)
		for _, tool := range []string{"Bash(go *)", "Bash(find *)"} {
			if slices.Contains(allowed, tool) {
				t.Errorf("%s: %s разрешён в песочнице: %v", mode, tool, allowed)
			}
			if !slices.Contains(denied, tool) {
				t.Errorf("%s: %s не запрещён в песочнице: %v", mode, tool, denied)
			}
		}
		if !slices.Contains(allowed, "Bash(grep *)") || !slices.Contains(denied, "Bash(git commit*)") {
			t.Errorf("%s: остальные инструменты не должны меняться: %v / %v", mode, allowed, denied)
		}
	}
}

func TestCLIWithoutSandboxKeepsTools(t *testing.T) {
	e := NewCLIExecutor("")
	args, _ := e.buildInvocation(esbxRequest(ModeImplement, nil))
	allowed, denied := esbxTools(t, args)
	for _, tool := range []string{"Bash(go *)", "Bash(find *)"} {
		if !slices.Contains(allowed, tool) {
			t.Errorf("%s должен быть разрешён без песочницы: %v", tool, allowed)
		}
		if slices.Contains(denied, tool) {
			t.Errorf("%s запрещён без песочницы: %v", tool, denied)
		}
	}
}

// Источники настроек в песочнице другие (sandbox-repo-trust), набор инструментов — тот же.
func TestCLISandboxReadOnlyUnchanged(t *testing.T) {
	e := NewCLIExecutor("")
	plain, _ := e.buildInvocation(esbxRequest(ModeReadOnly, nil))
	boxed, _ := e.buildInvocation(esbxRequest(ModeReadOnly, sandbox.Host{}))
	plainAllowed, plainDenied := esbxTools(t, plain)
	boxedAllowed, boxedDenied := esbxTools(t, boxed)
	if !slices.Equal(plainAllowed, boxedAllowed) || !slices.Equal(plainDenied, boxedDenied) {
		t.Fatalf("инструменты режима только чтения не должны меняться:\n%v\n%v", plain, boxed)
	}
}
