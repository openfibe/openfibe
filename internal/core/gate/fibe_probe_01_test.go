package gate_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gate"
)

// Зонд: Preflight — текст ошибки истёкшего срока называет заданный срок и подсказку и не
// путается с «не проходит гейт»; красный (red_green) и зелёный (regression) гейты в срок —
// как раньше.
func TestProbePreflightTimeoutMessageAndInTimeGates(t *testing.T) {
	for _, mode := range []gate.Mode{gate.ModeRedGreen, gate.ModeRegression} {
		_, err := gate.Preflight(context.Background(), t.TempDir(), mode, "sleep 5", 700*time.Millisecond)
		if !errors.Is(err, gate.ErrGateTimeout) {
			t.Fatalf("%s: ожидали ErrGateTimeout: %v", mode, err)
		}
		msg := err.Error()
		for _, want := range []string{"700ms", "--gate-timeout", "gate_timeout_min"} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: в тексте нет %q: %s", mode, want, msg)
			}
		}
		if strings.Contains(msg, "does not pass the gate") || strings.Contains(msg, "already green") {
			t.Errorf("%s: лишний текст: %s", mode, msg)
		}
	}

	if _, err := gate.Preflight(context.Background(), t.TempDir(), gate.ModeRedGreen, "exit 1", 5*time.Second); err != nil {
		t.Fatalf("red_green, красный гейт в срок: %v", err)
	}
	if _, err := gate.Preflight(context.Background(), t.TempDir(), gate.ModeRegression, "exit 0", 5*time.Second); err != nil {
		t.Fatalf("regression, зелёный гейт в срок: %v", err)
	}
	_, err := gate.Preflight(context.Background(), t.TempDir(), gate.ModeRegression, "exit 2", 5*time.Second)
	if err == nil || errors.Is(err, gate.ErrGateTimeout) || !strings.Contains(err.Error(), "does not pass the gate") {
		t.Fatalf("regression, красный гейт в срок: %v", err)
	}
}
