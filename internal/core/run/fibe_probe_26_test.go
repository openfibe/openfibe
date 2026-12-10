package run_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

type probe26Env struct {
	checks int
	err    error
}

func (e *probe26Env) Run(context.Context, string, string, ...string) (proc.Result, error) {
	return proc.Result{}, nil
}
func (e *probe26Env) Check(context.Context) error { e.checks++; return e.err }
func (e *probe26Env) Info() sandbox.Info          { return sandbox.Info{} }

func probe26Repo(t *testing.T, track bool) string {
	t.Helper()
	dir := t.TempDir()
	g := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@l", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	g("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".fibe", "profiles.yaml"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	g("add", "a.txt")
	if track {
		g("add", "-f", ".fibe/profiles.yaml")
	}
	g("commit", "-qm", "base")
	return dir
}

func TestProbeCheckSandboxNilEnvIgnoresTrackedConfig(t *testing.T) {
	cfg := &config.Config{RepoDir: probe26Repo(t, true), RepoExec: []string{"profiles.p.base_url"}}
	if err := run.CheckSandbox(context.Background(), nil, cfg); err != nil {
		t.Fatalf("без песочницы проверять нечего: %v", err)
	}
}

func TestProbeCheckSandboxNilOrEmptyConfigSkipsGit(t *testing.T) {
	env := &probe26Env{}
	if err := run.CheckSandbox(context.Background(), env, nil); err != nil || env.checks != 1 {
		t.Fatalf("nil cfg: %v, checks %d", err, env.checks)
	}
	// RepoDir не репозиторий, но опасных полей нет — git не спрашивается.
	cfg := &config.Config{RepoDir: filepath.Join(t.TempDir(), "нет"), RepoExec: nil}
	if err := run.CheckSandbox(context.Background(), env, cfg); err != nil || env.checks != 2 {
		t.Fatalf("пустой RepoExec: %v, checks %d", err, env.checks)
	}
}

func TestProbeCheckSandboxTrackedRefusesBeforeEnvCheck(t *testing.T) {
	env := &probe26Env{}
	cfg := &config.Config{RepoDir: probe26Repo(t, true), RepoExec: []string{"profiles.b.program", "profiles.a.base_url"}}
	err := run.CheckSandbox(context.Background(), env, cfg)
	if err == nil || env.checks != 0 {
		t.Fatalf("err %v, checks %d", err, env.checks)
	}
	for _, want := range []string{".fibe/profiles.yaml is tracked by git and sets profiles.b.program, profiles.a.base_url", "~/.config/fibe/profiles.yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("в ошибке нет %q: %v", want, err)
		}
	}
}

func TestProbeCheckSandboxUntrackedThenEnvErrorPropagates(t *testing.T) {
	boom := errors.New("boom")
	env := &probe26Env{err: boom}
	cfg := &config.Config{RepoDir: probe26Repo(t, false), RepoExec: []string{"profiles.p.base_url"}}
	if err := run.CheckSandbox(context.Background(), env, cfg); !errors.Is(err, boom) || env.checks != 1 {
		t.Fatalf("err %v, checks %d", err, env.checks)
	}
}

// Ошибка git при непустом RepoExec — отказ, песочница не проверяется.
func TestProbeCheckSandboxGitErrorRefuses(t *testing.T) {
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	env := &probe26Env{}
	cfg := &config.Config{RepoDir: t.TempDir(), RepoExec: []string{"profiles.p.program"}}
	if err := run.CheckSandbox(context.Background(), env, cfg); err == nil || env.checks != 0 {
		t.Fatalf("err %v, checks %d", err, env.checks)
	}
}
