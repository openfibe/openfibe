package proc_test

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// Зонд: запуск несуществующей программы — английская ошибка "start <name>: ..." с обёрнутой причиной.
func TestProbeStartFailureEnglish(t *testing.T) {
	name := "fibe-no-such-binary-xyz"
	_, err := proc.Run(context.Background(), t.TempDir(), nil, nil, time.Second, name)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.HasPrefix(err.Error(), "start "+name+": ") {
		t.Fatalf("unexpected message: %v", err)
	}
	for _, r := range err.Error() {
		if unicode.Is(unicode.Cyrillic, r) {
			t.Fatalf("Cyrillic in error: %v", err)
		}
	}
	var ee *exec.Error
	if !errors.As(err, &ee) {
		t.Fatalf("wrapped cause must be preserved: %v", err)
	}
}
