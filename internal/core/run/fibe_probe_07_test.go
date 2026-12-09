package run_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
)

func probeGateCheck(t *testing.T, rep *run.DoctorReport) run.DoctorCheck {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Name == "gate" {
			return c
		}
	}
	t.Fatalf("проверки gate нет: %+v", rep.Checks)
	return run.DoctorCheck{}
}

// Зонд: Doctor без срока и без ключа печатает умолчание 5m0s; срок из gate_timeout_min
// подхватывается вместе с cfg.GateCmd; явный срок важнее ключа; при истечении срок в тексте
// совпадает с заданным, а отмена контекста не выдаётся за истёкший срок.
func TestProbeDoctorGateTimeoutText(t *testing.T) {
	eng := run.NewEngine(nil, nil)
	dir := t.TempDir()

	c := probeGateCheck(t, eng.Doctor(context.Background(), dir, nil, "true", 0))
	if !c.OK || !strings.Contains(c.Details, "timeout=5m0s") {
		t.Fatalf("умолчание: %+v", c)
	}

	cfg := &config.Config{GateCmd: "exit 0", GateTimeoutMin: 3}
	c = probeGateCheck(t, eng.Doctor(context.Background(), dir, cfg, "", 0))
	if !c.OK || !strings.Contains(c.Details, "timeout=3m0s") {
		t.Fatalf("срок из конфига: %+v", c)
	}

	c = probeGateCheck(t, eng.Doctor(context.Background(), dir, cfg, "", 2*time.Minute))
	if !strings.Contains(c.Details, "timeout=2m0s") {
		t.Fatalf("явный срок: %+v", c)
	}

	start := time.Now()
	rep := eng.Doctor(context.Background(), dir, nil, "sleep 5", 500*time.Millisecond)
	c = probeGateCheck(t, rep)
	if c.OK || rep.OK || time.Since(start) > 4*time.Second {
		t.Fatalf("истёкший срок: %+v ok=%v dur=%s", c, rep.OK, time.Since(start))
	}
	if !strings.Contains(c.Details, "500ms") || !strings.Contains(c.Details, "dur=") {
		t.Fatalf("текст: %q", c.Details)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c = probeGateCheck(t, eng.Doctor(ctx, dir, nil, "sleep 5", time.Minute))
	if c.OK || strings.Contains(c.Details, "timed out") {
		t.Fatalf("отмена не должна выдаваться за истёкший срок: %+v", c)
	}
}
