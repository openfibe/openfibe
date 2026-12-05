package proc_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// Срок истёк во время работы процесса: он снят, TimedOut=true, ошибка — DeadlineExceeded.
func TestProbeDeadlineDuringRunKills(t *testing.T) {
	dir := t.TempDir()
	s := probeScript(t, dir, "slow.sh", "sleep 30 &\nwait\n")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := proc.Run(ctx, dir, nil, nil, 500*time.Millisecond, s)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ожидали DeadlineExceeded, получили %v", err)
	}
	if !res.TimedOut {
		t.Fatalf("ожидали TimedOut=true: %+v", res)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("процесс не был снят вовремя")
	}
}

// Самостоятельный выход с ненулевым кодом при живом контексте: код виден, ошибка не контекстная.
func TestProbeNaturalNonZeroLiveContext(t *testing.T) {
	dir := t.TempDir()
	s := probeScript(t, dir, "r.sh", "echo out\nexit 5\n")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := proc.Run(ctx, dir, nil, nil, time.Second, s)
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ожидали ошибку завершения процесса, получили %v", err)
	}
	if res.ExitCode != 5 || res.TimedOut {
		t.Fatalf("неожиданный результат %+v", res)
	}
}
