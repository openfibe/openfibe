package run

import (
	"context"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// prefer-swarm-for-code 2.1: кандидаты, дожим и эскалация получают наибольшую
// длительность проверки базы; после автора тестов она падает сразу.
func TestCheckDurationReachesCandidates(t *testing.T) {
	spec := taSpec(initDemoRepo(t), "check-dur", SliderBalanced)
	// Зелёная база «проверяется» секунду; с тестом автора проверка падает без задержки.
	spec.GateCmd = "go test -count=1 ./... && sleep 1"
	ex := &taRecorder{cand: func(executor.ExecRequest) {}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Repair == nil || !rep.Escalated {
		t.Fatalf("RunTask: %v, %+v", err, rep)
	}
	n := 0
	for _, r := range ex.reqs {
		if r.Mode != executor.ModeImplement {
			if r.CheckDuration != 0 {
				t.Errorf("режим %s получил длительность проверки", r.Mode)
			}
			continue
		}
		n++
		if r.CheckDuration < time.Second {
			t.Errorf("длительность проверки %s", r.CheckDuration)
		}
	}
	if n != 4 { // два кандидата, дожим, эскалация
		t.Errorf("исполнителей с правкой %d", n)
	}
}
