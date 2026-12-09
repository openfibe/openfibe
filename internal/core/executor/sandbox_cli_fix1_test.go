package executor

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox, правки по ревью 8d536ab (I2): rg --pre исполняет программу,
// sed -n 'w путь' и gofmt -cpuprofile пишут файл — в песочнице исполнителю cli они не выдаются.

func TestCLISandboxDropsRgAndSed(t *testing.T) {
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeTestOnly} {
		args, _ := e.buildInvocation(esbxRequest(mode, sandbox.Host{}))
		allowed, denied := esbxTools(t, args)
		for _, tool := range []string{"Bash(go *)", "Bash(find *)", "Bash(rg *)", "Bash(sed -n *)", "Bash(gofmt *)"} {
			if slices.Contains(allowed, tool) {
				t.Errorf("%s: %s разрешён в песочнице: %v", mode, tool, allowed)
			}
			if !slices.Contains(denied, tool) {
				t.Errorf("%s: %s не запрещён в песочнице: %v", mode, tool, denied)
			}
		}
		for _, tool := range []string{"Bash(grep *)", "Bash(cat *)", "Bash(head *)", "Bash(tail *)", "Bash(ls *)", "Bash(wc *)"} {
			if !slices.Contains(allowed, tool) {
				t.Errorf("%s: %s должен остаться разрешённым: %v", mode, tool, allowed)
			}
		}
	}
}

func TestCLIWithoutSandboxKeepsRgAndSed(t *testing.T) {
	e := NewCLIExecutor("")
	args, _ := e.buildInvocation(esbxRequest(ModeImplement, nil))
	allowed, denied := esbxTools(t, args)
	for _, tool := range []string{"Bash(rg *)", "Bash(sed -n *)", "Bash(gofmt *)"} {
		if !slices.Contains(allowed, tool) {
			t.Errorf("%s должен быть разрешён без песочницы: %v", tool, allowed)
		}
		if slices.Contains(denied, tool) {
			t.Errorf("%s запрещён без песочницы: %v", tool, denied)
		}
	}
}
