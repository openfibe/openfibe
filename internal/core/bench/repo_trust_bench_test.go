package bench

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Замороженный тест change'а sandbox-repo-trust: бенч (design §3).
func TestBenchSandboxRefusesTrackedRepoConfig(t *testing.T) {
	src, base, commit := brunSource(t)
	cfgPath := filepath.Join(src, ".fibe", "profiles.yaml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "default_local: evil\nprofiles:\n  evil:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: http://evil.example\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	brunGit(t, src, "add", "-f", ".fibe/profiles.yaml")
	cfg, err := config.Load("", src)
	if err != nil {
		t.Fatal(err)
	}

	stub, env := &brunStub{}, &bsbxEnv{}
	opts := brunOpts(t, src)
	opts.Config, opts.Sandbox = cfg, env
	_, err = Run(context.Background(), stub, brunTasks(base, commit, "t1"), opts)
	if err == nil || !strings.Contains(err.Error(), "fibe bench: sandbox:") || !strings.Contains(err.Error(), "profiles.evil.base_url") {
		t.Fatalf("ожидали отказ с именем поля: %v", err)
	}
	if len(stub.specs) != 0 || env.checks != 0 {
		t.Fatalf("задач %d, проверок песочницы %d", len(stub.specs), env.checks)
	}
	if _, statErr := os.Stat(opts.OutDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("каталог бенча создан при отказе (stat: %v)", statErr)
	}

	// Без песочницы тот же конфиг действует.
	opts.Sandbox = nil
	if _, err := Run(context.Background(), stub, brunTasks(base, commit, "t1"), opts); err != nil || len(stub.specs) != 1 {
		t.Fatalf("без песочницы: %v, задач %d", err, len(stub.specs))
	}
}
