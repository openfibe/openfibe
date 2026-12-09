package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// workspace-boundaries: агент claude в рабочей копии не поднимается в репозиторий пользователя.
func TestCLIEnvStaysInWorkspace(t *testing.T) {
	user := t.TempDir()
	ws := filepath.Join(user, ".fibe", "wt", "c1")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(user, "go.work"), []byte("go 1.22\n\nuse .\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, prof := range []config.Profile{
		{Name: "claude-sonnet", Kind: config.KindClaudeSub, Family: "claude", Lane: config.LanePaid, Model: "sonnet"},
		{Name: "stand", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, Model: "m", BaseURL: "http://127.0.0.1:1"},
	} {
		_, env := NewCLIExecutor("").buildInvocation(ExecRequest{WorkDir: ws, Prompt: "p", Profile: prof, Mode: ModeImplement})
		got := map[string]string{}
		for _, kv := range env {
			k, v, _ := strings.Cut(kv, "=")
			got[k] = v
		}
		if !strings.HasSuffix(got["GIT_CEILING_DIRECTORIES"], filepath.Dir(ws)) {
			t.Errorf("%s: GIT_CEILING_DIRECTORIES=%q", prof.Name, got["GIT_CEILING_DIRECTORIES"])
		}
		if got["GOWORK"] != "off" {
			t.Errorf("%s: GOWORK=%q", prof.Name, got["GOWORK"])
		}
	}
}
