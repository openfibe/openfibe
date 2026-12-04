package proc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeScript пишет исполняемый bash-скрипт в каталог dir.
func writeScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/usr/bin/env bash\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// cancelWhenReady отменяет контекст, как только дочерний процесс создал маркер готовности
// (или по истечении 10 с — тогда тест упадёт на проверке результата).
func cancelWhenReady(path string, cancel context.CancelFunc) {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
}

// Процесс, вышедший по SIGTERM с кодом 0, не должен скрывать отмену контекста.
func TestRunCanceledReturnsContextErrorOnZeroExit(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "graceful.sh", "trap 'exit 0' TERM\ntouch ready\nsleep 30 &\nwait\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go cancelWhenReady(filepath.Join(dir, "ready"), cancel)

	res, err := Run(ctx, dir, nil, nil, 5*time.Second, script)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали ошибку context.Canceled, получили err=%v (exit=%d)", err, res.ExitCode)
	}
	if res.TimedOut {
		t.Fatalf("отмена — не таймаут: TimedOut должен быть false")
	}
}

// На уже отменённом контексте процесс не запускается вовсе.
func TestRunDoesNotStartOnCanceledContext(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Несуществующий бинарник: если бы запуск состоялся, ошибка была бы «файл не найден», а не отмена.
	_, err := Run(ctx, dir, nil, nil, time.Second, filepath.Join(dir, "нет-такого-бинарника"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("на отменённом контексте ожидали context.Canceled без попытки запуска, получили %v", err)
	}

	script := writeScript(t, dir, "mark.sh", "touch started\n")
	_, err = Run(ctx, dir, nil, nil, time.Second, script)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали context.Canceled, получили %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, statErr := os.Stat(filepath.Join(dir, "started")); statErr == nil {
		t.Fatalf("процесс не должен запускаться на отменённом контексте")
	}
}

// Таймаут по-прежнему отличим от отмены.
func TestRunDeadlineStillReportsTimedOut(t *testing.T) {
	dir := t.TempDir()
	script := writeScript(t, dir, "slow.sh", "sleep 30\n")

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	res, err := Run(ctx, dir, nil, nil, 200*time.Millisecond, script)
	if !res.TimedOut {
		t.Fatalf("ожидали TimedOut=true при истечении дедлайна, получили %+v (err=%v)", res, err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ожидали context.DeadlineExceeded, получили %v", err)
	}
}
