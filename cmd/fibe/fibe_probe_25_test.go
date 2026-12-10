package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pbRun(t *testing.T, gate string, env []string) {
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

// С GIT_DIR/GIT_WORK_TREE/GIT_COMMON_DIR чужого репозитория git во временном каталоге
// видит свой репозиторий, а в чужом каталоге ничего не появляется.
func TestProbeTempRepoToplevel(t *testing.T) {
	tmp := t.TempDir()
	dump := filepath.Join(t.TempDir(), "top")
	other := t.TempDir()
	env := []string{"GIT_DIR=" + filepath.Join(other, ".git"), "GIT_WORK_TREE=" + other,
		"GIT_COMMON_DIR=" + filepath.Join(other, ".git")}
	gate := "cd '" + tmp + "' && echo x > x.txt && git init -q . && git add -A && git rev-parse --show-toplevel > '" + dump + "'"
	pbRun(t, gate, env)
	data, err := os.ReadFile(dump)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(tmp)
	got, _ := filepath.EvalSymlinks(strings.TrimSpace(string(data)))
	if got != want {
		t.Errorf("toplevel %q, ожидали %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(other, ".git")); err == nil {
		t.Errorf("в чужом каталоге появился .git")
	}
}
