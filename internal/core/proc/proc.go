// Package proc запускает внешние процессы в собственной группе процессов (Setpgid)
// и корректно завершает всю группу (SIGTERM -> SIGKILL) при отмене контекста.
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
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
	// Lingered — команда вышла, а её фоновый процесс держал вывод (только RunNoLinger).
	Lingered bool
}

// output копит вывод процесса. После close запись — ошибка: копирование
// прекращается, и оставшийся процесс память не расходует.
type output struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	closed bool
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return 0, io.ErrClosedPipe
	}
	return o.buf.Write(p)
}

func (o *output) close() []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	return o.buf.Bytes()
}

// DefaultGracePeriod — пауза между SIGTERM и SIGKILL для группы процессов.
const DefaultGracePeriod = 3 * time.Second

// Run запускает команду в каталоге dir в отдельной группе процессов и ждёт, пока
// закроется её вывод. Снятую команду ждёт не дольше двух пауз grace: процесс,
// ушедший в свою сессию, сигнал группе не получает и может держать вывод сколько угодно.
func Run(ctx context.Context, dir string, env []string, stdin []byte, grace time.Duration, name string, args ...string) (Result, error) {
	return run(ctx, dir, env, stdin, grace, false, name, args...)
}

// RunNoLinger — Run, который и после обычного выхода команды ждёт её вывод не дольше
// grace: оставшиеся в группе процессы снимаются, ушедшие в свою сессию работают дальше.
func RunNoLinger(ctx context.Context, dir string, env []string, stdin []byte, grace time.Duration, name string, args ...string) (Result, error) {
	return run(ctx, dir, env, stdin, grace, true, name, args...)
}

func run(ctx context.Context, dir string, env []string, stdin []byte, grace time.Duration, noLinger bool, name string, args ...string) (Result, error) {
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
	if noLinger {
		cmd.WaitDelay = grace
	}
	var stdout, stderr output
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	t0 := time.Now()
	if err := cmd.Start(); err != nil {
		return Result{Duration: time.Since(t0)}, fmt.Errorf("start %s: %w", name, err)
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
				select {
				case waitErr = <-done:
				case <-time.After(grace):
					waitErr = exec.ErrWaitDelay
				}
			}
		}
	}

	res := Result{
		Stdout:   stdout.close(),
		Stderr:   stderr.close(),
		TimedOut: timedOut,
		Duration: time.Since(t0),
	}

	if errors.Is(waitErr, exec.ErrWaitDelay) && !killed {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		res.Lingered, waitErr = true, nil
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
