package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRecoveryGate(t *testing.T) {
	root := initDemoRepo(t)
	g := RecoveryGate{Command: "test -f calc.go && test ! -e local", Timeout: 3 * time.Second}
	if err := os.WriteFile(filepath.Join(root, "local"), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(pass, timeout, fail bool) {
		t.Helper()
		v, err := g.Check(t.Context(), root, "HEAD", nil)
		if v.Passed != pass || v.TimedOut != timeout || (err != nil) != fail {
			t.Fatal(v, err)
		}
	}
	check(true, false, false)
	g.Command = "exit 7"
	check(false, false, false)
	g.Command = "sleep 10"
	g.Timeout = 100 * time.Millisecond
	check(false, true, false)
	g.Timeout = 5 * time.Second
	g.Setup = "exit 2"
	check(false, false, true)
	if err := os.WriteFile(filepath.Join(root, ".git", "info", "exclude"), []byte("node_modules/\n"), 0644); err != nil {
		t.Fatal(err)
	}
	g.Setup = "mkdir -p node_modules && touch node_modules/ok"
	g.Deps = []string{"node_modules"}
	g.Command = "test -f node_modules/ok"
	check(true, false, false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := g.Check(ctx, root, "HEAD", nil); err == nil {
		t.Fatal("cancelled gate")
	}
}
