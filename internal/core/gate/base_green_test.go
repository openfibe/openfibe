package gate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// add-test-author: зелёная база в red_green распознаётся сентинелом ErrBaseGreen,
// текст ошибки прежний; прочие исходы предполётной проверки — не ErrBaseGreen.

func TestPreflightBaseGreenSentinel(t *testing.T) {
	_, err := Preflight(context.Background(), t.TempDir(), ModeRedGreen, "true", 5*time.Second)
	if !errors.Is(err, ErrBaseGreen) {
		t.Fatalf("зелёный гейт в red_green — ожидали ErrBaseGreen, получили %v", err)
	}
	if !strings.Contains(err.Error(), "--gate-mode regression") {
		t.Fatalf("текст ошибки должен остаться прежним и подсказывать --gate-mode regression: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "gate is already green on the base commit in red_green mode") {
		t.Fatalf("текст ошибки должен остаться прежним: %q", err.Error())
	}
}

func TestPreflightRedBaseIsNotBaseGreen(t *testing.T) {
	if _, err := Preflight(context.Background(), t.TempDir(), ModeRedGreen, "exit 1", 5*time.Second); err != nil {
		t.Fatalf("красный гейт в red_green — без ошибки, получили %v", err)
	}
}

func TestPreflightRegressionRedIsNotBaseGreen(t *testing.T) {
	_, err := Preflight(context.Background(), t.TempDir(), ModeRegression, "exit 1", 5*time.Second)
	if err == nil {
		t.Fatalf("красная база в regression — ошибка")
	}
	if errors.Is(err, ErrBaseGreen) {
		t.Fatalf("красная база в regression не должна распознаваться как ErrBaseGreen: %v", err)
	}
}

func TestPreflightTimeoutIsNotBaseGreen(t *testing.T) {
	_, err := Preflight(context.Background(), t.TempDir(), ModeRedGreen, "sleep 5", 300*time.Millisecond)
	if errors.Is(err, ErrBaseGreen) || !errors.Is(err, ErrGateTimeout) {
		t.Fatalf("истёкший срок — ErrGateTimeout, не ErrBaseGreen: %v", err)
	}
}
