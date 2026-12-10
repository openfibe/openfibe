package gitx_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Зонд: при env == nil Run берёт окружение процесса (с вычисткой *_PATHSPECS),
// собственные настройки сильнее пользовательских, а -c вызывающего — сильнее собственных.
func TestProbeRunNilEnvAndConfigPrecedence(t *testing.T) {
	dir := t.TempDir()
	global := filepath.Join(dir, "gitconfig")
	body := "[diff]\n\tnoprefix = true\n\tmnemonicPrefix = true\n\tcontext = 0\n\tsrcPrefix = x/\n" +
		"[color]\n\tui = always\n\tdiff = always\n[commit]\n\tgpgsign = true\n"
	if err := os.WriteFile(global, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("HOME", dir)
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	t.Setenv("GIT_PROBE_NILENV", "seen")

	get := func(args ...string) string {
		t.Helper()
		res, err := gitx.Run(context.Background(), dir, nil, nil, args...)
		if err != nil {
			t.Fatalf("Run %v: %v", args, err)
		}
		return strings.TrimSpace(string(res.Stdout))
	}

	want := map[string]string{
		"diff.noprefix":       "false",
		"diff.mnemonicprefix": "false",
		"diff.context":        "3",
		"diff.srcprefix":      "a/",
		"diff.dstprefix":      "b/",
		"color.diff":          "false",
		"commit.gpgsign":      "false",
		"core.hookspath":      "/dev/null",
	}
	for k, v := range want {
		if got := get("config", "--get", k); got != v {
			t.Errorf("%s = %q, ожидалось %q", k, got, v)
		}
	}
	// настройка вызывающего идёт после собственных
	if got := get("-c", "diff.context=7", "config", "--get", "diff.context"); got != "7" {
		t.Errorf("diff.context с -c вызывающего = %q, ожидалось 7", got)
	}
	// окружение процесса
	env := get("-c", "alias.envdump=!env", "envdump")
	if !strings.Contains(env, "GIT_PROBE_NILENV=seen") {
		t.Error("окружение процесса не передано при env == nil")
	}
	if strings.Contains(env, "GIT_LITERAL_PATHSPECS=") {
		t.Error("GIT_LITERAL_PATHSPECS не убрана при env == nil")
	}
}
