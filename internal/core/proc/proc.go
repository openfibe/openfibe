// Package proc запускает внешние процессы в собственной группе процессов (Setpgid)
// и корректно завершает всю группу (SIGTERM -> SIGKILL) при отмене контекста.
package proc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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

// output копит вывод процесса из своего канала. Каналы свои, а не exec.Cmd: тот
// сообщает об удержанном выводе только при нулевом коде команды.
// close закрывает канал: оставшийся процесс не держит ни память, ни горутину.
type output struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	tee    io.Writer // вывод идёт сюда по мере появления и не копится
	closed bool
	r, w   *os.File
}

// copy читает канал до конца: пока его не закроют все процессы, получившие вывод.
func (o *output) copy() error {
	_, err := io.Copy(o, o.r)
	_ = o.r.Close()
	return err
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return 0, io.ErrClosedPipe
	}
	if o.tee != nil {
		return o.tee.Write(p)
	}
	return o.buf.Write(p)
}

func (o *output) close() []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	_ = o.r.Close()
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

// RunStream — Run, у которого стандартный вывод идёт в out по мере появления
// (поток claude, add-gui 6.3); Result.Stdout пуст.
func RunStream(ctx context.Context, dir string, env []string, stdin []byte, grace time.Duration, out io.Writer, name string, args ...string) (Result, error) {
	return RunObserved(ctx, dir, env, stdin, grace, out, nil, name, args...)
}

// RunObserved сообщает о фактическом старте до чтения вывода процесса.
func RunObserved(ctx context.Context, dir string, env []string, stdin []byte, grace time.Duration, out io.Writer, started func(), name string, args ...string) (Result, error) {
	return start(ctx, dir, env, input(stdin), grace, false, out, started, name, args...)
}

// RunPipe — RunStream, у которого ввод процесс читает из stdin по мере записи
// (codex app-server). Файл закрывает вызывающий, когда процесс вышел.
func RunPipe(ctx context.Context, dir string, env []string, stdin *os.File, grace time.Duration, out io.Writer, name string, args ...string) (Result, error) {
	return start(ctx, dir, env, stdin, grace, false, out, nil, name, args...)
}

func input(stdin []byte) io.Reader {
	if stdin == nil {
		return nil
	}
	return bytes.NewReader(stdin)
}

func run(ctx context.Context, dir string, env []string, stdin []byte, grace time.Duration, noLinger bool, name string, args ...string) (Result, error) {
	return start(ctx, dir, env, input(stdin), grace, noLinger, nil, nil, name, args...)
}

func start(ctx context.Context, dir string, env []string, stdin io.Reader, grace time.Duration, noLinger bool, out io.Writer, started func(), name string, args ...string) (Result, error) {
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
		cmd.Stdin = stdin
	}
	stdout, stderr := output{tee: out}, output{}
	var err error
	if stdout.r, stdout.w, err = os.Pipe(); err != nil {
		return Result{}, fmt.Errorf("create output pipe: %w", err)
	}
	if stderr.r, stderr.w, err = os.Pipe(); err != nil {
		_, _ = stdout.r.Close(), stdout.w.Close()
		return Result{}, fmt.Errorf("create output pipe: %w", err)
	}
	cmd.Stdout = stdout.w
	cmd.Stderr = stderr.w
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	t0 := time.Now()
	err = cmd.Start()
	// Запись остаётся только у процесса: иначе конец вывода не наступит.
	_, _ = stdout.w.Close(), stderr.w.Close()
	if err != nil {
		_, _ = stdout.r.Close(), stderr.r.Close()
		return Result{Duration: time.Since(t0)}, fmt.Errorf("start %s: %w", name, err)
	}

	if started != nil {
		started()
	}
	copied := make(chan error, 2)
	go func() { copied <- stdout.copy() }()
	go func() { copied <- stderr.copy() }()

	// held: команда вышла, а вывод ещё держат. Читать после done.
	held := false
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		var expired <-chan time.Time
		if noLinger {
			expired = time.After(grace)
		}
		for range 2 {
			select {
			case copyErr := <-copied:
				if err == nil {
					err = copyErr
				}
			case <-expired:
				held = true
				done <- err
				return
			}
		}
		done <- err
	}()

	var waitErr error
	finished := true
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
					finished, waitErr = false, exec.ErrWaitDelay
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

	// При любом коде и при остановке: держащий вывод мог не послушать SIGTERM.
	if finished && held {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		res.Lingered = !killed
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
