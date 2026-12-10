package gitx_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: Run убирает GIT_*_PATHSPECS из переданного окружения, не трогает остальное
// и не меняет срез вызывающего.
func TestProbeRunStripsPathspecsEnv(t *testing.T) {
	dir := t.TempDir()
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_GLOB_PATHSPECS=1",
		"GIT_NOGLOB_PATHSPECS=1",
		"GIT_ICASE_PATHSPECS=1",
		"GIT_PROBE_KEEP=yes",
		"PROBE_PATHSPECS=keep2",
	}
	orig := append([]string(nil), env...)

	res, err := gitx.Run(context.Background(), dir, env, nil, "-c", "alias.envdump=!env", "envdump")
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("Run: err=%v exit=%d stderr=%s", err, res.ExitCode, res.Stderr)
	}
	out := string(res.Stdout)
	for _, name := range []string{"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"} {
		if strings.Contains(out, name+"=") {
			t.Errorf("%s не убрана из окружения git", name)
		}
	}
	for _, keep := range []string{"GIT_PROBE_KEEP=yes", "PROBE_PATHSPECS=keep2"} {
		if !strings.Contains(out, keep) {
			t.Errorf("%s потеряна", keep)
		}
	}
	if len(env) != len(orig) {
		t.Fatalf("срез вызывающего изменён: %v", env)
	}
	for i := range env {
		if env[i] != orig[i] {
			t.Errorf("env[%d] = %q, было %q", i, env[i], orig[i])
		}
	}
}
