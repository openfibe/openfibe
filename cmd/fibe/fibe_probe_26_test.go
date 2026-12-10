package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pcRun(t *testing.T, gate string, env []string) {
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

// Остальное окружение (git-настройки и не-git) доходит до гейта без изменений.
func TestProbeOtherEnvKept(t *testing.T) {
	want := map[string]string{
		"GIT_AUTHOR_NAME": "а", "GIT_COMMITTER_EMAIL": "c@example.invalid", "GIT_TERMINAL_PROMPT": "0",
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_COUNT": "2", "GIT_CONFIG_KEY_0": "a.b", "GIT_CONFIG_VALUE_0": "1",
		"GIT_CONFIG_KEY_1": "c.d", "GIT_CONFIG_VALUE_1": "2", "GIT_CONFIG_PARAMETERS": "'x.y'='z'",
		"PROBE_PLAIN": "значение",
	}
	var env []string
	for n, v := range want {
		env = append(env, n+"="+v)
	}
	dump := filepath.Join(t.TempDir(), "env")
	pcRun(t, "env > '"+dump+"'", env)
	data, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if n, v, ok := strings.Cut(line, "="); ok {
			got[n] = v
		}
	}
	for n, v := range want {
		if got[n] != v {
			t.Errorf("%s: %q, ожидали %q", n, got[n], v)
		}
	}
}
