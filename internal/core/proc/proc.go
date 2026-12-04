// Package proc запускает внешние процессы в собственной группе процессов (Setpgid)
// и корректно завершает всю группу (SIGTERM -> SIGKILL) при отмене контекста.
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

// Result хранит результат завершения внешнего процесса.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
	TimedOut bool
	Duration time.Duration
}

// DefaultGracePeriod — пауза между SIGTERM и SIGKILL для группы процессов.
const DefaultGracePeriod = 3 * time.Second

// Run запускает команду в каталоге dir в отдельной группе процессов.
func Run(ctx context.Context, dir string, env []string, stdin []byte, grace time.Duration, name string, args ...string) (Result, error) {
	if grace <= 0 {
		grace = DefaultGracePeriod
	}
	// На уже отменённом контексте процесс не запускается вовсе: отмена видна вызывающему сразу.
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = env
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	t0 := time.Now()
	if err := cmd.Start(); err != nil {
		return Result{Duration: time.Since(t0)}, fmt.Errorf("запуск %s: %w", name, err)
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var waitErr error
	timedOut := false

	select {
	case waitErr = <-done:
	case <-ctx.Done():
		timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		pid := cmd.Process.Pid
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		select {
		case waitErr = <-done:
		case <-time.After(grace):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			waitErr = <-done
		}
	}

	res := Result{
		Stdout:   stdout.Bytes(),
		Stderr:   stderr.Bytes(),
		TimedOut: timedOut,
		Duration: time.Since(t0),
	}

	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = -1
		}
	}
	// Если процесс завершён веткой ctx.Done(), отмена видна вызывающему всегда,
	// независимо от кода выхода: процесс, вышедший по SIGTERM с кодом 0, не скрывает отмену.
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	// Без отмены прежний контракт: ошибка завершения процесса (например, ненулевой код) видна вызывающему.
	return res, waitErr
}
