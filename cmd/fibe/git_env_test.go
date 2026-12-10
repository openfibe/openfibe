package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Замороженные тесты change'а hook-git-env: fibe, запущенный из git-хука или alias,
// не передаёт адрес репозитория пользователя ни своему git, ни гейту.

// TestGitEnvMain — не тест, а настоящий main() в отдельном процессе: его запускает geDoctor.
func TestGitEnvMain(t *testing.T) {
	args := os.Getenv("FIBE_GIT_ENV_MAIN")
	if args == "" {
		t.Skip("вспомогательный процесс")
	}
	os.Args = append([]string{"fibe"}, strings.Split(args, "\n")...)
	main()
	os.Exit(0)
}

func geGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// geRepo — репозиторий пользователя с одним коммитом и профилем недоступного стенда.
func geRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	geGit(t, repo, "init", "-q", "-b", "main")
	for p, body := range map[string]string{
		"a.txt": "a\n",
		".fibe/profiles.yaml": "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    executor: native\n" +
			"    family: qwen\n    lane: free\n    base_url: http://127.0.0.1:1\n",
	} {
		full := filepath.Join(repo, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	geGit(t, repo, "add", "-A")
	geGit(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "base")
	return repo
}

// geDoctor запускает настоящий main() с doctor --cheap и командой гейта gate;
// env дописывается к окружению процесса. Гейт обязан пройти.
func geDoctor(t *testing.T, repo, gate string, env []string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestGitEnvMain$")
	cmd.Dir = repo
	home := t.TempDir()
	cmd.Env = append(append(os.Environ(), "HOME="+home, "FIBE_JOURNAL="+filepath.Join(home, "journal.db"),
		"FIBE_GIT_ENV_MAIN=doctor\n--cheap\n--repo\n"+repo+"\n--gate\n"+gate), env...)
	out, _ := cmd.CombinedOutput() // стенд недоступен, код выхода 1
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "[OK]") && strings.Contains(line, "gate") {
			return
		}
	}
	t.Fatalf("гейт doctor не прошёл:\n%s", out)
}

// Сценарий «Гейт пишет в свой временный репозиторий».
func TestHookGitEnvKeepsUserIndex(t *testing.T) {
	repo := geRepo(t)
	index := filepath.Join(repo, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	gate := "cd '" + tmp + "' && echo x > x.txt && git init -q . && git add -A"
	geDoctor(t, repo, gate, []string{"GIT_DIR=" + filepath.Join(repo, ".git"), "GIT_INDEX_FILE=" + index})
	if _, err := os.Stat(filepath.Join(tmp, ".git", "index")); err != nil {
		t.Errorf("у временного репозитория нет своего индекса: %v", err)
	}
	if after, err := os.ReadFile(index); err != nil || !bytes.Equal(after, before) {
		t.Errorf("индекс пользователя изменён (%v):\n%s", err, geGit(t, repo, "status", "--porcelain"))
	}
}

// geEnv — переменные GIT_* из вывода env.
func geEnv(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if name, val, ok := strings.Cut(line, "="); ok && strings.HasPrefix(name, "GIT_") {
			out[name] = val
		}
	}
	return out
}

// Сценарий «Полный список»: имена берутся у установленного git.
func TestHookGitEnvDropsAllRepoVariables(t *testing.T) {
	repo := geRepo(t)
	keep := []string{"GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"}
	names := append(strings.Fields(geGit(t, repo, "rev-parse", "--local-env-vars")), "GIT_NAMESPACE", "GIT_QUARANTINE_PATH")
	var env []string
	for _, n := range names {
		if !slices.Contains(keep, n) {
			env = append(env, n+"="+filepath.Join(repo, "нет-такого"))
		}
	}
	if len(env) < 10 {
		t.Fatalf("git назвал слишком мало переменных: %v", names)
	}
	dump := filepath.Join(t.TempDir(), "env")
	geDoctor(t, repo, "env > '"+dump+"'", env)
	got := geEnv(t, dump)
	for _, n := range names {
		if _, ok := got[n]; ok && !slices.Contains(keep, n) {
			t.Errorf("гейт получил %s=%s", n, got[n])
		}
	}
}

// Сценарий «Настройки пользователя».
func TestHookGitEnvKeepsUserSettings(t *testing.T) {
	repo := geRepo(t)
	want := map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_PARAMETERS": "'user.name'='параметр'", "GIT_CONFIG_COUNT": "1",
		"GIT_CONFIG_KEY_0": "user.email", "GIT_CONFIG_VALUE_0": "u@example.invalid", "GIT_AUTHOR_NAME": "автор",
		"GIT_SSH_COMMAND": "ssh -o BatchMode=yes",
	}
	var env []string
	for n, v := range want {
		env = append(env, n+"="+v)
	}
	dump := filepath.Join(t.TempDir(), "env")
	geDoctor(t, repo, "env > '"+dump+"'", env)
	got := geEnv(t, dump)
	for n, v := range want {
		if got[n] != v {
			t.Errorf("%s: %q, ожидали %q", n, got[n], v)
		}
	}
}
