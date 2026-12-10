package executor

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Замороженный тест change'а cli-readonly-sandbox: при sandbox.enabled в настройках claude
// исполняет любую команду Bash без вопроса, и агент чтения пишет в репозиторий.
func TestCLIReadOnlyKeepsBashPrompts(t *testing.T) {
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeReadOnly, ModeImplement, ModeTestOnly} {
		for envName, env := range map[string]sandbox.Env{"без песочницы": nil, "песочница": sandbox.Host{}} {
			for lane, req := range map[string]ExecRequest{"локальный": ssetRequest(mode, env), "платный": esbxRequest(mode, env)} {
				name := string(mode) + ", " + envName + ", " + lane
				args, _ := e.buildInvocation(req)
				if mode != ModeReadOnly && lane == "платный" {
					if slices.Contains(args, "--settings") {
						t.Errorf("%s: лишний --settings: %q", name, args)
					}
					continue
				}
				set := ssetParse(t, args)
				if mode != ModeReadOnly {
					if set["sandbox"] != nil {
						t.Errorf("%s: лишний раздел sandbox: %s", name, set["sandbox"])
					}
					continue
				}
				var got map[string]any
				if err := json.Unmarshal(set["sandbox"], &got); err != nil || !reflect.DeepEqual(got, map[string]any{"autoAllowBashIfSandboxed": false}) {
					t.Errorf("%s: раздел sandbox = %s (%v)", name, set["sandbox"], err)
				}
				if lane == "платный" && len(set) != 1 {
					t.Errorf("%s: лишние разделы в --settings: %v", name, set)
				}
			}
		}
	}
}
