package gate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Спека gate-verification «Регрессия на красной базе»: причина содержит вывод гейта.
func TestPreflightRegressionRedShowsOutput(t *testing.T) {
	_, err := PreflightIn(context.Background(), sandbox.Host{}, t.TempDir(), ModeRegression, "echo boom; exit 1", 30*time.Second)
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "regression") {
		t.Fatalf("err = %v", err)
	}
	// Хвост ограничен 2000 байтами.
	_, err = PreflightIn(context.Background(), sandbox.Host{}, t.TempDir(), ModeRegression, "head -c 5000 /dev/zero | tr '\\0' x; echo; echo END; exit 1", 30*time.Second)
	if err == nil || !strings.Contains(err.Error(), "END") || len(err.Error()) > 2300 {
		t.Fatalf("err of %d bytes: %.200v", len(err.Error()), err)
	}
}
