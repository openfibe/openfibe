package run

import (
	"context"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
)

const DefaultRepairTimeout = 30 * time.Minute
const repairGrace = 30 * time.Second

func ResolveRepairTimeout(d time.Duration, c *config.Config) time.Duration {
	if d > 0 {
		return d
	}
	if c != nil && c.RepairTimeoutMin > 0 {
		return time.Duration(c.RepairTimeoutMin) * time.Minute
	}
	return DefaultRepairTimeout
}

// Рабочая горутина не меняет отчёт, даже если переживёт срок отмены.
func repairCall[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() { v, e := fn(); done <- result{v, e} }()
	select {
	case r := <-done:
		return r.value, r.err
	case <-ctx.Done():
	}
	timer := time.NewTimer(repairGrace)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.value, r.err
	case <-timer.C:
		var zero T
		return zero, ctx.Err()
	}
}
