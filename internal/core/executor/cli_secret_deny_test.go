package executor

import (
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

var csdNames = []string{".env", ".env.*", "*.pem", "*.key", "id_rsa*", "id_ed25519*", "id_ecdsa*"}

func csdLocal() config.Profile {
	return config.Profile{Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, Model: "qwen/x", BaseURL: "http://127.0.0.1:1"}
}

// Сценарий «Запреты в каждом режиме».
func TestCLISecretFilesDeniedInEveryMode(t *testing.T) {
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeTestOnly, ModeReadOnly} {
		for _, local := range []bool{false, true} {
			for _, env := range []sandbox.Env{nil, sandbox.Host{}} {
				req := esbxRequest(mode, env)
				if local {
					req.Profile = csdLocal()
				}
				args, _ := e.buildInvocation(req)
				allowed, denied := esbxTools(t, args)
				for _, name := range csdNames {
					for _, tool := range []string{"Read", "Edit"} {
						rule := tool + "(//**/" + name + ")"
						if !slices.Contains(denied, rule) {
							t.Errorf("%s, локальный=%v, песочница=%v: нет запрета %s: %v", mode, local, env != nil, rule, denied)
						}
						if slices.Contains(allowed, rule) {
							t.Errorf("%s: %s попало в разрешённые", mode, rule)
						}
					}
				}
			}
		}
	}
}

// Сценарий «Прежние списки не меняются».
func TestCLISecretDenyKeepsOtherTools(t *testing.T) {
	gitDenied := []string{
		"Bash(git commit*)", "Bash(git push*)", "Bash(git checkout*)",
		"Bash(git reset*)", "Bash(git stash*)", "Bash(git switch*)", "Bash(git clean*)",
	}
	cases := []struct {
		name            string
		mode            Mode
		env             sandbox.Env
		allowed, denied []string
	}{
		{"implement", ModeImplement, nil, []string{
			"Bash(go *)", "Bash(gofmt *)", "Bash(git status*)",
			"Bash(ls *)", "Bash(cat *)", "Bash(grep *)", "Bash(rg *)",
			"Bash(find *)", "Bash(head *)", "Bash(tail *)", "Bash(wc *)", "Bash(sed -n *)",
		}, gitDenied},
		{"implement в песочнице", ModeImplement, sandbox.Host{}, []string{
			"Bash(git status*)",
			"Bash(ls *)", "Bash(cat *)", "Bash(grep *)",
			"Bash(head *)", "Bash(tail *)", "Bash(wc *)",
		}, append(slices.Clone(gitDenied), "Bash(go *)", "Bash(find *)", "Bash(rg *)", "Bash(sed -n *)", "Bash(gofmt *)")},
		{"test_only", ModeTestOnly, nil, []string{
			"Bash(go *)", "Bash(gofmt *)", "Bash(git status*)",
			"Bash(ls *)", "Bash(cat *)", "Bash(grep *)", "Bash(rg *)",
			"Bash(find *)", "Bash(head *)", "Bash(tail *)", "Bash(wc *)", "Bash(sed -n *)",
		}, gitDenied},
		{"readonly", ModeReadOnly, nil, []string{
			"Read", "Grep", "Glob", "Bash(git status*)", "Bash(ls *)", "Bash(cat *)",
		}, []string{
			"Edit", "Write", "NotebookEdit",
			"Bash(git commit*)", "Bash(git push*)", "Bash(git checkout*)", "Bash(git reset*)",
		}},
	}
	e := NewCLIExecutor("")
	for _, c := range cases {
		args, _ := e.buildInvocation(esbxRequest(c.mode, c.env))
		allowed, denied := esbxTools(t, args)
		if !slices.Equal(allowed, c.allowed) {
			t.Errorf("%s: разрешённые изменились:\n%v\n%v", c.name, allowed, c.allowed)
		}
		rest := slices.DeleteFunc(slices.Clone(denied), func(rule string) bool { return strings.Contains(rule, "(//**/") })
		if !slices.Equal(rest, c.denied) {
			t.Errorf("%s: запреты изменились:\n%v\n%v", c.name, rest, c.denied)
		}
		if len(denied)-len(rest) > 2*len(csdNames) {
			t.Errorf("%s: лишние правила секретов: %v", c.name, denied)
		}
	}
}

// Сценарий «Имена те же, что у встроенного исполнителя».
func TestCLISecretDenyNames(t *testing.T) {
	e := NewCLIExecutor("")
	args, _ := e.buildInvocation(esbxRequest(ModeImplement, nil))
	_, denied := esbxTools(t, args)
	matches := func(name string) bool {
		return slices.ContainsFunc(denied, func(rule string) bool {
			pat, ok := strings.CutPrefix(rule, "Read(//**/")
			if !ok {
				return false
			}
			m, err := path.Match(strings.TrimSuffix(pat, ")"), name)
			return err == nil && m
		})
	}
	for _, name := range []string{".env", ".env.local", "server.pem", "tls.key", "id_rsa", "id_ed25519.pub", "id_ecdsa"} {
		if !matches(name) {
			t.Errorf("%s должен быть закрыт: %v", name, denied)
		}
	}
	for _, name := range []string{"env.go", "main.go", "monkey.go", "identity"} {
		if matches(name) {
			t.Errorf("%s закрыт по ошибке", name)
		}
	}
}
