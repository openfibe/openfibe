package executor

import (
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Замороженный тест change'а cli-readonly-mode: режим разрешений claude задаёт fibe, иначе
// действует defaultMode из настроек, и с bypassPermissions агент чтения пишет куда угодно.
func TestCLIPermissionModeIsExplicit(t *testing.T) {
	e := NewCLIExecutor("")
	local := config.Profile{Name: "qwen", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, Model: "qwen/q", BaseURL: "http://127.0.0.1:1"}
	for mode, want := range map[Mode]string{ModeReadOnly: "default", ModeImplement: "acceptEdits", ModeTestOnly: "acceptEdits"} {
		for envName, env := range map[string]sandbox.Env{"без песочницы": nil, "песочница": sandbox.Host{}} {
			for _, isLocal := range []bool{true, false} {
				req := esbxRequest(mode, env)
				if isLocal {
					req.Profile = local
				}
				args, _ := e.buildInvocation(req)
				var got []string
				for i, a := range args {
					if a == "--permission-mode" && i+1 < len(args) {
						got = append(got, args[i+1])
					}
					if strings.HasPrefix(a, "--permission-mode=") || strings.Contains(a, "dangerously") {
						t.Errorf("%s, %s, локальный=%v: лишний аргумент %s", mode, envName, isLocal, a)
					}
				}
				if !slices.Equal(got, []string{want}) {
					t.Errorf("%s, %s, локальный=%v: --permission-mode %v, ожидали один %q", mode, envName, isLocal, got, want)
				}
				// Флаг стоит до списков инструментов: внутри них он стал бы именем инструмента.
				if i, a := slices.Index(args, "--permission-mode"), slices.Index(args, "--allowedTools"); i >= a {
					t.Errorf("%s, %s, локальный=%v: --permission-mode не перед --allowedTools: %v", mode, envName, isLocal, args)
				}
			}
		}
	}
}
