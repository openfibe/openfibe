package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lateCtx моделирует срок или отмену, наступившие сразу после того, как процесс завершился сам:
// канал Done никогда не закрывается (система сигнал не отправляет), а Err становится ненулевой,
// как только процесс создал файл-маркер перед выходом.
type lateCtx struct {
	context.Context
	marker string
	err    error
}

func (c lateCtx) Done() <-chan struct{} { return nil }

func (c lateCtx) Err() error {
	if _, statErr := os.Stat(c.marker); statErr == nil {
		return c.err
	}
	return nil
}

// Процесс завершился сам с кодом 0, срок истёк следом: результат не теряется.
func TestRunKeepsResultWhenDeadlinePassesAfterNaturalExit(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "ok.sh", "echo готово\ntouch marker\n")
	ctx := lateCtx{Context: context.Background(), marker: filepath.Join(dir, "marker"), err: context.DeadlineExceeded}

	res, err := Run(ctx, dir, nil, nil, time.Second, script)
	if err != nil {
		t.Fatalf("процесс завершился сам — ошибки быть не должно, получили %v", err)
	}
	if res.ExitCode != 0 || res.TimedOut {
		t.Fatalf("ожидали код 0 без TimedOut, получили %+v", res)
	}
	if !strings.Contains(string(res.Stdout), "готово") {
		t.Fatalf("вывод процесса должен дойти до вызывающего, получили %q", string(res.Stdout))
	}
}

// Процесс завершился сам с ненулевым кодом, контекст отменён следом: это код выхода, а не отмена.
func TestRunKeepsExitCodeWhenCanceledAfterNaturalExit(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "red.sh", "echo красный >&2\ntouch marker\nexit 3\n")
	ctx := lateCtx{Context: context.Background(), marker: filepath.Join(dir, "marker"), err: context.Canceled}

	res, err := Run(ctx, dir, nil, nil, time.Second, script)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("самостоятельный выход не должен превращаться в ошибку контекста, получили %v", err)
	}
	if err == nil {
		t.Fatalf("ненулевой код выхода по-прежнему виден вызывающему как ошибка завершения процесса")
	}
	if res.ExitCode != 3 || res.TimedOut {
		t.Fatalf("ожидали код 3 без TimedOut, получили %+v", res)
	}
	if !strings.Contains(string(res.Stderr), "красный") {
		t.Fatalf("stderr процесса должен дойти до вызывающего, получили %q", string(res.Stderr))
	}
}

// Срок истёк до запуска: процесс не запускается, вызов помечен как таймаут.
// Отменённый до запуска контекст таймаутом не считается.
func TestRunExpiredDeadlineBeforeStartIsTimedOut(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "mark.sh", "touch started\n")

	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	res, err := Run(ctx, dir, nil, nil, time.Second, script)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ожидали context.DeadlineExceeded, получили %v", err)
	}
	if !res.TimedOut {
		t.Fatalf("срок, истёкший до запуска, должен давать TimedOut=true, получили %+v", res)
	}

	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	res, err = Run(cctx, dir, nil, nil, time.Second, script)
	if !errors.Is(err, context.Canceled) || res.TimedOut {
		t.Fatalf("отмена до запуска — context.Canceled без TimedOut, получили err=%v res=%+v", err, res)
	}

	time.Sleep(100 * time.Millisecond)
	if _, statErr := os.Stat(filepath.Join(dir, "started")); statErr == nil {
		t.Fatalf("процесс не должен запускаться на истёкшем или отменённом контексте")
	}
}
