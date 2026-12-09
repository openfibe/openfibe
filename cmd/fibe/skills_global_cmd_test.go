package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// restrict-allow-shell-global: скилл репозитория из allow_shell — без разрешения shell.
func TestCmdSkillsRepoSkillInAllowShell(t *testing.T) {
	home := scHome(t)
	repo := t.TempDir()
	scWrite(t, filepath.Join(repo, ".agents", "skills", "ver"), "---\nname: ver\n---\n!`echo 42`\n")
	if err := os.MkdirAll(filepath.Join(home, ".config", "fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "fibe", "profiles.yaml"), []byte("skills:\n  allow_shell: [ver]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := scRun("--repo", repo)
	if code != 0 {
		t.Fatalf("код %d: %s", code, stderr)
	}
	for _, want := range []string{"stub (1)", "allow_shell without a skill in ~/.claude/skills: ver"} {
		if !strings.Contains(out, want) {
			t.Fatalf("вывод должен содержать %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "allowed") {
		t.Fatalf("скиллу репозитория shell не разрешается:\n%s", out)
	}
}
