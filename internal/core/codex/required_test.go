package codex_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/review"
)

func TestRequiredCodexIdentityAndAccess(t *testing.T) {
	for _, tc := range []struct{ model, login, want string }{
		{"fake", "", "passed"}, {"different", "", "blocked"}, {"fake", "Not logged in\n", "blocked"},
	} {
		script := codextest.Script{Login: tc.login, App: codextest.App{Turns: []codextest.Turn{{Replies: []codextest.Reply{{Text: `{"model":"fake","sha":"abc","verdict":"approve","findings":[]}`}}}}}}
		if tc.login != "" {
			script.LoginExit = 1
		}
		bin, dir := codextest.InstallLocal(t, script)
		p := config.Profile{Name: "codex", Kind: config.KindCodexSub, Family: "gpt", Model: tc.model, Program: bin, Lane: config.LanePaid}
		got := review.RunRequired(t.Context(), codex.New(), review.RequiredInput{SHA: "abc", Profile: p})
		if got.State != tc.want {
			t.Fatal(tc, got)
		}
		started := false
		for _, q := range codextest.Requests(dir) {
			if q.Method == "turn/start" {
				started = true
				if !strings.Contains(string(q.Params), "outputSchema") {
					t.Fatal("schema missing")
				}
			}
		}
		if started != (tc.want == "passed") {
			t.Fatal(tc, started)
		}
	}
}
