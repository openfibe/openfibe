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

// Агент перехватил TERM и вышел с кодом 0 после отмены: это всё равно «снят по контексту».
func TestProbeCancelTrapExitZeroStillCanceled(t *testing.T) {
	dir := t.TempDir()
	s := probeScript(t, dir, "z.sh", "trap 'exit 0' TERM\ntouch ready\nsleep 30 &\nwait\n")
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
		t.Fatalf("ожидали Canceled, получили %v", err)
	}
	if res.TimedOut {
		t.Fatalf("TimedOut должен быть false при отмене")
	}
}

// Отменённый до запуска контекст: Canceled, TimedOut=false, процесс не запущен.
func TestProbeCanceledBeforeStart(t *testing.T) {
	dir := t.TempDir()
	s := probeScript(t, dir, "m.sh", "touch started\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := proc.Run(ctx, dir, nil, nil, time.Second, s)
	if !errors.Is(err, context.Canceled) || res.TimedOut {
		t.Fatalf("ожидали Canceled без TimedOut, получили %v %+v", err, res)
	}
	time.Sleep(100 * time.Millisecond)
	if _, e := os.Stat(filepath.Join(dir, "started")); e == nil {
		t.Fatalf("процесс не должен запускаться")
	}
}
