package proc_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

func probeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/usr/bin/env bash\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// Отмена при ненулевом коде выхода по TERM всё равно возвращает context.Canceled.
func TestProbeCancelNonZeroExit(t *testing.T) {
	dir := t.TempDir()
	s := probeScript(t, dir, "s.sh", "trap 'exit 7' TERM\ntouch ready\nsleep 30 &\nwait\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for i := 0; i < 1000; i++ {
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	res, err := proc.Run(ctx, dir, nil, nil, 5*time.Second, s)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали Canceled, получили %v (exit=%d)", err, res.ExitCode)
	}
	if res.TimedOut {
		t.Fatalf("TimedOut должен быть false")
	}
}

// Уже истёкший дедлайн: процесс не запускается, ошибка — DeadlineExceeded.
func TestProbeExpiredDeadlineNoStart(t *testing.T) {
	dir := t.TempDir()
	s := probeScript(t, dir, "m.sh", "touch started\n")
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(5 * time.Millisecond)
	_, err := proc.Run(ctx, dir, nil, nil, time.Second, s)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ожидали DeadlineExceeded, получили %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, e := os.Stat(filepath.Join(dir, "started")); e == nil {
		t.Fatalf("процесс не должен запускаться")
	}
}
