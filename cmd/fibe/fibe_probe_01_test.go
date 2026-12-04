package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/run"
)

func TestProbeSignalContextSIGHUP(t *testing.T) {
	if signal.Ignored(syscall.SIGHUP) {
		t.Skip("SIGHUP игнорируется окружением")
	}
	ctx, stop := signalContext(context.Background(), nil)
	defer stop()
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("SIGHUP должен отменять контекст")
	}
}

func TestProbeRunExitCodeEdges(t *testing.T) {
	if got := runExitCode(nil, nil, true); got != 130 {
		t.Fatalf("interrupted с nil/nil = %d, ожидали 130", got)
	}
	if got := runExitCode(&run.RunReport{Status: run.StatusInterrupted}, nil, false); got != 130 {
		t.Fatalf("статус INTERRUPTED без флага = %d, ожидали 130", got)
	}
}
