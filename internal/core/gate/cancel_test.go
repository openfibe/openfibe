package gate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Отмена контекста во время гейта — ошибка отмены, а не красный результат,
// даже если команда гейта вышла по SIGTERM с ненулевым кодом.
func TestRunCanceledReturnsCancelErrorNotRedResult(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()

	res, err := Run(ctx, dir, "trap 'exit 1' TERM; touch ready; sleep 30 & wait", time.Minute)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали ошибку отмены контекста, получили err=%v (exit=%d)", err, res.ExitCode)
	}
	if res.Passed {
		t.Fatalf("прерванный гейт не может быть зелёным")
	}
	if res.TimedOut {
		t.Fatalf("отмена — не таймаут: TimedOut должен быть false")
	}
}

// Обычный красный гейт и таймаут гейта остаются штатными результатами без ошибки.
func TestRunRedAndTimeoutStayRegularResults(t *testing.T) {
	dir := t.TempDir()

	res, err := Run(context.Background(), dir, "exit 2", time.Minute)
	if err != nil || res.Passed || res.ExitCode != 2 {
		t.Fatalf("красный гейт — штатный результат без ошибки: res=%+v err=%v", res, err)
	}

	res, err = Run(context.Background(), dir, "sleep 30", 150*time.Millisecond)
	if err != nil || !res.TimedOut || res.Passed {
		t.Fatalf("таймаут гейта — штатный результат с TimedOut=true: res=%+v err=%v", res, err)
	}
}
