package gate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// slowGate — гейт, который не уложится в короткий срок; pid потомка пишется в файл.
const slowGate = "sleep 5 & echo $! > child.pid; wait"

// assertChildGone ждёт исчезновения процесса, pid которого гейт записал в child.pid.
func assertChildGone(t *testing.T, dir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "child.pid"))
	if err != nil {
		t.Fatalf("гейт не записал pid потомка: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("pid потомка: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("потомок гейта %d жив после возврата Preflight", pid)
}

func TestPreflightTimeoutIsError(t *testing.T) {
	for _, mode := range []Mode{ModeRedGreen, ModeRegression} {
		t.Run(string(mode), func(t *testing.T) {
			dir := t.TempDir()
			start := time.Now()
			res, err := Preflight(context.Background(), dir, mode, slowGate, 300*time.Millisecond)
			if elapsed := time.Since(start); elapsed >= 5*time.Second {
				t.Fatalf("Preflight должен вернуться по сроку, а не ждать гейт: %s", elapsed)
			}
			if !errors.Is(err, ErrGateTimeout) {
				t.Fatalf("истёкший срок предполётного гейта — ошибка ErrGateTimeout, получили err=%v res=%+v", err, res)
			}
			if !res.TimedOut {
				t.Fatalf("результат должен нести TimedOut=true: %+v", res)
			}
			msg := err.Error()
			for _, want := range []string{"300ms", "--gate-timeout", "gate_timeout_min"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("ошибка должна содержать %q: %q", want, msg)
				}
			}
			if strings.Contains(msg, "does not pass the gate") {
				t.Fatalf("истёкший срок не должен выдаваться за красный базовый коммит: %q", msg)
			}
			assertChildGone(t, dir)
		})
	}
}

// Страховка: красный гейт, завершившийся сам в срок, — RED, предполётная проверка проходит.
func TestPreflightRedWithinTimeoutStillPasses(t *testing.T) {
	res, err := Preflight(context.Background(), t.TempDir(), ModeRedGreen, "exit 1", time.Minute)
	if err != nil || res.TimedOut || res.ExitCode != 1 {
		t.Fatalf("красный гейт в срок должен пройти предполётную проверку: res=%+v err=%v", res, err)
	}
}

// Отмена раньше срока — ошибка отмены, а не истёкший срок.
func TestPreflightCanceledBeforeTimeoutIsCancel(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(dir, "child.pid")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	_, err := Preflight(ctx, dir, ModeRedGreen, slowGate, 3*time.Second)
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrGateTimeout) {
		t.Fatalf("ожидали ошибку отмены, а не истёкший срок: %v", err)
	}
}

// lateCancelCtx — контекст, который сообщает отмену (Err) с момента at, но не закрывает Done:
// срок дочернего контекста гейта истекает «одновременно» с отменой вызывающего.
type lateCancelCtx struct {
	context.Context
	at   time.Time
	done chan struct{}
}

func (c lateCancelCtx) Done() <-chan struct{} { return c.done }
func (c lateCancelCtx) Err() error {
	if time.Now().After(c.at) {
		return context.Canceled
	}
	return nil
}

// Отмена вызывающего, совпавшая с истечением срока гейта, важнее срока.
func TestPreflightCancelWinsOverSimultaneousTimeout(t *testing.T) {
	for _, mode := range []Mode{ModeRedGreen, ModeRegression} {
		t.Run(string(mode), func(t *testing.T) {
			ctx := lateCancelCtx{Context: context.Background(), at: time.Now().Add(100 * time.Millisecond), done: make(chan struct{})}
			res, err := Preflight(ctx, t.TempDir(), mode, slowGate, 300*time.Millisecond)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("ожидали ошибку отмены контекста, получили err=%v res=%+v", err, res)
			}
			if errors.Is(err, ErrGateTimeout) {
				t.Fatalf("при отменённом контексте ошибка не должна быть ErrGateTimeout: %v", err)
			}
		})
	}
}
