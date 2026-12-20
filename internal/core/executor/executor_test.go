package executor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
)

func TestCLIExecutorLocalAndPaidInvocation(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args.txt")
	envFile := filepath.Join(dir, "env.txt")

	fakeBin := filepath.Join(dir, "fake-claude.sh")
	script := `#!/usr/bin/env bash
printf '%s\n' "$@" > "` + argsFile + `"
env > "` + envFile + `"
cat >/dev/null
printf '{"result":"ok","structured_output":{"verdict":"winner"},"num_turns":7,"is_error":false,"usage":{"input_tokens":100,"cache_read_input_tokens":50,"output_tokens":42}}\n'
`
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	exec := NewCLIExecutor(fakeBin)
	res, err := exec.Run(context.Background(), ExecRequest{
		WorkDir: dir,
		Prompt:  "test prompt",
		Profile: config.Profile{
			Name:    "basalt",
			Kind:    config.KindLocalStand,
			Family:  "qwen",
			Lane:    config.LaneFree,
			BaseURL: "http://127.0.0.1:8004",
			Model:   "qwen/qwen4-35b-a3b",
		},
		Mode:    ModeImplement,
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.TimedOut || res.ExitCode != 0 || res.Turns != 7 || res.InputTokens != 150 || res.OutputTokens != 42 {
		t.Fatalf("неожиданный ExecResult: %+v", res)
	}

	gotArgs, _ := os.ReadFile(argsFile)
	gotEnv, _ := os.ReadFile(envFile)
	argsStr := string(gotArgs)
	envStr := string(gotEnv)

	for _, want := range []string{"--bare", "qwen/qwen4-35b-a3b", "Bash(git commit*)", "--permission-mode"} {
		if !strings.Contains(argsStr, want) {
			t.Fatalf("в аргументах нет %q:\n%s", want, argsStr)
		}
	}
	if !strings.Contains(envStr, "ANTHROPIC_BASE_URL=http://127.0.0.1:8004") {
		t.Fatalf("в env нет ANTHROPIC_BASE_URL:\n%s", envStr)
	}

	// Проверяем read-only paid вызов с --json-schema.
	resPaid, err := exec.Run(context.Background(), ExecRequest{
		WorkDir: dir,
		Prompt:  "judge prompt",
		Profile: config.Profile{
			Name:   "claude-sonnet",
			Kind:   config.KindClaudeSub,
			Family: "claude",
			Lane:   config.LanePaid,
			Model:  "sonnet",
		},
		Mode:       ModeReadOnly,
		JSONSchema: `{"type":"object"}`,
		Timeout:    5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Run paid: %v", err)
	}
	if string(resPaid.StructuredOutput) != `{"verdict":"winner"}` {
		t.Fatalf("ожидали structured_output, получили %s", string(resPaid.StructuredOutput))
	}
	gotArgs, _ = os.ReadFile(argsFile)
	argsStr = string(gotArgs)
	for _, want := range []string{"--setting-sources", "--json-schema", "Edit", "Write"} {
		if !strings.Contains(argsStr, want) {
			t.Fatalf("в paid/readonly аргументах нет %q:\n%s", want, argsStr)
		}
	}
}

func TestCLIExecutorTimeoutKillsGroup(t *testing.T) {
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "slow-claude.sh")
	script := "#!/usr/bin/env bash\nsleep 10\n"
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	exec := NewCLIExecutor(fakeBin)
	exec.GracePeriod = 100 * time.Millisecond

	res, err := exec.Run(context.Background(), ExecRequest{
		WorkDir: dir,
		Prompt:  "hang",
		Profile: config.Profile{Kind: config.KindClaudeSub, Model: "sonnet"},
		Mode:    ModeReadOnly,
		Timeout: 150 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("таймаут не должен возвращать ошибку запуска: %v", err)
	}
	if !res.TimedOut {
		t.Fatalf("ожидали TimedOut=true, получили %+v", res)
	}
}

func TestCLIResponseModel(t *testing.T) {
	for _, tc := range []struct{ usage, want string }{{`{"served":{}}`, "served"}, {`{"served":{},"other":{}}`, ""}, {`{}`, ""}} {
		dir := t.TempDir()
		bin := filepath.Join(dir, "fake")
		if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\necho '{\"modelUsage\":"+tc.usage+",\"structured_output\":{\"model\":\"self-reported\"}}'\n"), 0755); err != nil {
			t.Fatal(err)
		}
		r, err := NewCLIExecutor(bin).Run(t.Context(), ExecRequest{Profile: config.Profile{Kind: config.KindClaudeSub, Model: "expected"}, Mode: ModeReadOnly, WorkDir: dir})
		if err != nil || r.ResponseModel != tc.want {
			t.Fatal(tc, r, err)
		}
	}
}
