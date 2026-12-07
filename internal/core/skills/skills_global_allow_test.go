package skills

import (
	"context"
	"strings"
	"testing"
)

// restrict-allow-shell-global: allow_shell действует только для скиллов глобального корня.

func TestAllowShellOnlyGlobalRoot(t *testing.T) {
	global, agents, claude := t.TempDir(), t.TempDir(), t.TempDir()
	writeSkill(t, global, "g", skillMD("g", "!`echo g`"))
	writeSkill(t, agents, "ver", skillMD("ver", "!`echo 42`"))
	writeSkill(t, claude, "cl", skillMD("cl", "!`echo c`"))
	cat, err := Discover([]Root{{"global", global}, {"agents", agents}, {"claude", claude}}, []string{"ver", "g", "cl"})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	for name, want := range map[string]bool{"g": true, "ver": false, "cl": false} {
		s := tFind(cat, name)
		if s == nil || s.ShellAllowed != want {
			t.Fatalf("%s: ShellAllowed должен быть %v: %+v", name, want, s)
		}
	}
	if strings.Join(cat.UnknownAllowShell, ",") != "ver,cl" {
		t.Fatalf("unknown_allow_shell — имена без глобального скилла в порядке конфига: %v", cat.UnknownAllowShell)
	}
}

func TestRepoSkillInAllowShellIsStubbed(t *testing.T) {
	agents := t.TempDir()
	writeSkill(t, agents, "ver", skillMD("ver", "до !`echo 42` после"))
	cat, err := Discover([]Root{{"global", t.TempDir()}, {"agents", agents}}, []string{"ver"})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	called := false
	res, err := Prepare(context.Background(), Request{
		Catalog: cat, Explicit: []string{"ver"}, Task: "t", RepoRoot: t.TempDir(),
		Shell: func(context.Context, string, string) (string, error) { called = true; return "42", nil },
	})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if called || !strings.Contains(res.Block, "до "+ShellStub+" после") {
		t.Fatalf("вставка скилла репозитория должна стать заглушкой: called=%v %q", called, res.Block)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "ver") || !strings.Contains(res.Warnings[0], "~/.claude/skills") {
		t.Fatalf("предупреждение должно называть скилл и ~/.claude/skills: %v", res.Warnings)
	}
}
