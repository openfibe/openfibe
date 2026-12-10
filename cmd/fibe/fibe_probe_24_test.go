package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// paRun запускает настоящий main() через тестовый двоичный файл (TestGitEnvMain)
// с doctor --cheap и командой гейта.
func paRun(t *testing.T, gate string, env []string) {
	t.Helper()
	repo := t.TempDir()
	git := func(args ...string) {
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	prof := filepath.Join(repo, ".fibe", "profiles.yaml")
	if err := os.MkdirAll(filepath.Dir(prof), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    executor: native\n    family: qwen\n    lane: free\n    base_url: http://127.0.0.1:1\n"
	if err := os.WriteFile(prof, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "base")
	cmd := exec.Command(os.Args[0], "-test.run=^TestGitEnvMain$")
	cmd.Dir = repo
	home := t.TempDir()
	cmd.Env = append(append(os.Environ(), "HOME="+home, "FIBE_JOURNAL="+filepath.Join(home, "journal.db"),
		"FIBE_GIT_ENV_MAIN=doctor\n--cheap\n--repo\n"+repo+"\n--gate\n"+gate), env...)
	out, _ := cmd.CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "[OK]") && strings.Contains(line, "gate") {
			return
		}
	}
	t.Fatalf("гейт doctor не прошёл:\n%s", out)
}

func paEnv(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if n, v, ok := strings.Cut(line, "="); ok {
			out[n] = v
		}
	}
	return out
}

// Каждая переменная из списка design убирается (в т.ч. GIT_CONFIG, но не GIT_CONFIG_GLOBAL).
func TestProbeEachRepoVarDropped(t *testing.T) {
	names := []string{"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_COMMON_DIR", "GIT_CONFIG", "GIT_DIR", "GIT_GRAFT_FILE",
		"GIT_IMPLICIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_NAMESPACE", "GIT_NO_REPLACE_OBJECTS", "GIT_OBJECT_DIRECTORY",
		"GIT_PREFIX", "GIT_QUARANTINE_PATH", "GIT_REPLACE_REF_BASE", "GIT_SHALLOW_FILE", "GIT_WORK_TREE"}
	var env []string
	for _, n := range names {
		env = append(env, n+"=/нет/такого")
	}
	env = append(env, "GIT_CONFIG_GLOBAL=/dev/null")
	dump := filepath.Join(t.TempDir(), "env")
	paRun(t, "env > '"+dump+"'", env)
	got := paEnv(t, dump)
	for _, n := range names {
		if v, ok := got[n]; ok {
			t.Errorf("гейт получил %s=%s", n, v)
		}
	}
	if got["GIT_CONFIG_GLOBAL"] != "/dev/null" {
		t.Errorf("GIT_CONFIG_GLOBAL потерян: %q", got["GIT_CONFIG_GLOBAL"])
	}
}
