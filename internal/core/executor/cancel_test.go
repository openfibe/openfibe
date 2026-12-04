package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
)

// runCanceledFake запускает фальшивый claude, который по SIGTERM выполняет onTerm,
// и отменяет контекст вызывающего, как только агент начал работу.
func runCanceledFake(t *testing.T, onTerm string) (ExecResult, error) {
	t.Helper()
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "fake-claude.sh")
	script := "#!/usr/bin/env bash\ntrap '" + onTerm + "' TERM\ntouch ready\nsleep 30 &\nwait\n"
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()

	exec := NewCLIExecutor(fakeBin)
	exec.GracePeriod = 5 * time.Second
	return exec.Run(ctx, ExecRequest{
		WorkDir: dir,
		Prompt:  "работай",
		Profile: config.Profile{Kind: config.KindClaudeSub, Model: "sonnet"},
		Mode:    ModeReadOnly,
		Timeout: time.Minute,
	})
}

// Агент вышел по SIGTERM с ненулевым кодом: отмена не должна превращаться в «результат агента».
func TestCLIExecutorCanceledWithNonZeroExitReturnsCancelError(t *testing.T) {
	res, err := runCanceledFake(t, "exit 3")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали ошибку отмены контекста, получили err=%v (exit=%d)", err, res.ExitCode)
	}
	if res.TimedOut {
		t.Fatalf("отмена вызывающим — не таймаут: TimedOut должен быть false")
	}
}

// Агент вышел по SIGTERM с кодом 0 и успел напечатать конверт ответа: это всё равно отмена.
func TestCLIExecutorCanceledWithZeroExitAndOutputReturnsCancelError(t *testing.T) {
	res, err := runCanceledFake(t, `echo "{\"result\":\"обрывок\",\"is_error\":false}"; exit 0`)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали ошибку отмены контекста, получили err=%v (result=%q)", err, res.ResultText)
	}
	if res.TimedOut {
		t.Fatalf("отмена вызывающим — не таймаут: TimedOut должен быть false")
	}
}
