package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func probeStderr(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	code := fn()
	os.Stderr = old
	w.Close()
	return code, <-done
}

// Зонд: --gate-timeout — нечисловое значение у run/doctor и любое значение у select — не успех;
// отрицательное у doctor и run называет команду и значение, run не доходит до чтения --spec.
func TestProbeGateTimeoutFlagEdges(t *testing.T) {
	code, out := probeStderr(t, func() int { return cmdDoctor([]string{"--gate-timeout", "-5"}) })
	if code != 2 || !strings.Contains(out, "fibe doctor:") || !strings.Contains(out, "--gate-timeout") || !strings.Contains(out, "-5") {
		t.Fatalf("doctor -5: code=%d out=%q", code, out)
	}
	if code, _ := probeStderr(t, func() int { return cmdDoctor([]string{"--gate-timeout", "abc"}) }); code != 2 {
		t.Fatalf("doctor abc: code=%d", code)
	}
	if code, _ := probeStderr(t, func() int { return cmdRun([]string{"--gate-timeout", "1.5"}) }); code != 2 {
		t.Fatalf("run 1.5: code=%d", code)
	}
	code, out = probeStderr(t, func() int {
		return cmdRun([]string{"--gate-timeout=-7", "--spec", "/nonexistent/spec.md"})
	})
	if code != 2 || !strings.Contains(out, "fibe run:") || !strings.Contains(out, "-7") {
		t.Fatalf("run -7: code=%d out=%q", code, out)
	}
	if code, _ := probeStderr(t, func() int { return cmdSelect([]string{"--gate-timeout", "3"}) }); code == 0 {
		t.Fatalf("select не должен принимать --gate-timeout")
	}
}
