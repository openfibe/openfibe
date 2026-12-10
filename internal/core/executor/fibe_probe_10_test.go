package executor_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// Зонд: процесс на стенде видит managed=1 и пустую creds.
func TestProbe10ProcessEnvOnStand(t *testing.T) {
	t.Setenv("CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "0")
	t.Setenv("CLAUDE_CODE_HOST_CREDS_FILE", "/x")
	dir := t.TempDir()
	out := filepath.Join(dir, "env.txt")
	bin := filepath.Join(dir, "a.sh")
	script := "#!/bin/sh\ncat >/dev/null\nprintf 'M=%s\\nC=[%s]\\n' \"$CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST\" \"$CLAUDE_CODE_HOST_CREDS_FILE\" > '" + out + "'\necho '{\"result\":\"ok\"}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	p := config.Profile{Name: "p", Model: "m", Kind: config.KindLocalStand, BaseURL: "http://127.0.0.1:8004"}
	if _, err := executor.NewCLIExecutor(bin).Run(context.Background(), executor.ExecRequest{WorkDir: dir, Prompt: "x", Profile: p, Mode: executor.ModeReadOnly, Timeout: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if s := string(b); !strings.Contains(s, "M=1\n") || !strings.Contains(s, "C=[]\n") {
		t.Errorf("окружение процесса: %q", s)
	}
}
