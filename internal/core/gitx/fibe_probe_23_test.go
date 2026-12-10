package gitx_test

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: пробелы и табы по краям GIT_CONFIG_COUNT не сбрасывают счёт в 0: новые пары идут после пользовательских.
func TestProbeGuardEnvTrimsConfigCount(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, v := range []string{" 2", "\t2", "  2"} {
		in := []string{"GIT_CONFIG_COUNT=" + v, "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=1", "GIT_CONFIG_KEY_1=c.d", "GIT_CONFIG_VALUE_1=2"}
		env, err := gitx.GuardEnv(context.Background(), dir, in)
		if err != nil {
			t.Fatal(err)
		}
		hasKey2 := false
		last := ""
		for i, e := range env {
			k, val, _ := strings.Cut(e, "=")
			if k == "GIT_CONFIG_KEY_2" {
				hasKey2 = true
			}
			if k == "GIT_CONFIG_COUNT" {
				last = val
			}
			if i >= len(in) && (k == "GIT_CONFIG_KEY_0" || k == "GIT_CONFIG_KEY_1") {
				t.Errorf("%q: пользовательский номер перекрыт: %s", v, e)
			}
		}
		if !hasKey2 || last == "" || last == "0" || last == "2" || last == "3" {
			t.Errorf("%q: count=%q, KEY_2=%v", v, last, hasKey2)
		}
	}
}

// Зонд: Run сохраняет пользовательскую настройку из окружения при пробелах вокруг COUNT.
func TestProbeRunKeepsUserConfigWithSpacedCount(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	p22Git(t, dir, "init", "-q")
	p22Git(t, dir, "commit", "-q", "--allow-empty", "-m", "x")
	for _, v := range []string{" 1", "  1", "\t1"} {
		res, err := gitx.Run(context.Background(), dir, []string{"GIT_CONFIG_COUNT=" + v, "GIT_CONFIG_KEY_0=core.abbrev", "GIT_CONFIG_VALUE_0=12"}, nil, "rev-parse", "--short", "HEAD")
		if got := strings.TrimSpace(string(res.Stdout)); err != nil || len(got) != 12 {
			t.Errorf("%q: %q, %v", v, got, err)
		}
	}
}
