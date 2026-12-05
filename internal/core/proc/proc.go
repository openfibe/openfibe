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
	// На уже отменённом или истёкшем контексте процесс не запускается вовсе:
	// ошибка видна вызывающему сразу, истёкший срок помечается таймаутом.
	if err := ctx.Err(); err != nil {
		return Result{TimedOut: errors.Is(err, context.DeadlineExceeded)}, err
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
	// killed: процесс снят именно по контексту (сигнал отправлялся). Если процесс успел
	// завершиться сам к моменту отмены, его результат сохраняется и отменой не считается.
	killed := false

	select {
	case waitErr = <-done:
	case <-ctx.Done():
		select {
		case waitErr = <-done: // процесс успел завершиться сам — берём его результат
		default:
			killed = true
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
	// Если процесс снят по контексту, ошибка контекста видна вызывающему всегда,
	// независимо от кода выхода: процесс, вышедший по SIGTERM с кодом 0, не скрывает отмену.
	if killed {
		return res, ctx.Err()
	}
	// Самостоятельно завершившийся процесс отдаёт свой результат и ошибку завершения
	// (например, ненулевой код) даже при отменённом или истёкшем позже контексте.
	return res, waitErr
}
