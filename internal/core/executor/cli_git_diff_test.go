package executor

import (
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Замороженный тест change'а cli-git-diff-output: git diff --output пишет файл по любому пути,
// поэтому заранее не разрешается. Читающий git diff claude пропускает сам.
func TestCLIGitDiffNotPreapproved(t *testing.T) {
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeTestOnly, ModeReadOnly} {
		for name, env := range map[string]sandbox.Env{"без песочницы": nil, "песочница": sandbox.Host{}} {
			args, _ := e.buildInvocation(esbxRequest(mode, env))
			allowed, denied := esbxTools(t, args)
			for _, tool := range slices.Concat(allowed, denied) {
				if strings.Contains(tool, "git diff") {
					t.Errorf("%s, %s: правило %s", mode, name, tool)
				}
			}
			if !slices.Contains(allowed, "Bash(git status*)") {
				t.Errorf("%s, %s: git status должен остаться разрешён: %v", mode, name, allowed)
			}
		}
	}
}
