package run

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// «Передача версии»: DefaultExecutor строит исполнителей с именем клиента из
// второго аргумента; сами исполнители подключены.
func TestOCGoDefaultExecutor(t *testing.T) {
	for _, ua := range []string{"v0.3.0", ""} {
		d, ok := DefaultExecutor(nil, ua).(executor.Dispatch)
		if !ok || d.CLI == nil || d.Native == nil {
			t.Fatalf("UserAgent %q: исполнитель %T", ua, DefaultExecutor(nil, ua))
		}
	}
}