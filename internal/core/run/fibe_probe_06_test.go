package run_test

import (
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
)

// Зонд: граничные значения ResolveGateTimeout — отрицательные срок и ключ конфигурации
// не считаются заданными.
func TestProbeResolveGateTimeoutNegativeValues(t *testing.T) {
	cases := []struct {
		name string
		d    time.Duration
		cfg  *config.Config
		want time.Duration
	}{
		{"отрицательный срок, конфиг задан", -time.Minute, &config.Config{GateTimeoutMin: 7}, 7 * time.Minute},
		{"отрицательный срок, nil", -time.Second, nil, run.DefaultGateTimeout},
		{"отрицательный ключ", 0, &config.Config{GateTimeoutMin: -2}, run.DefaultGateTimeout},
		{"срок важнее конфига", 90 * time.Second, &config.Config{GateTimeoutMin: 7}, 90 * time.Second},
		{"минимальный положительный", time.Nanosecond, &config.Config{GateTimeoutMin: 7}, time.Nanosecond},
	}
	for _, c := range cases {
		if got := run.ResolveGateTimeout(c.d, c.cfg); got != c.want {
			t.Errorf("%s: ожидали %s, получили %s", c.name, c.want, got)
		}
	}
	if run.DefaultGateTimeout != 5*time.Minute {
		t.Fatalf("DefaultGateTimeout = %s", run.DefaultGateTimeout)
	}
}
