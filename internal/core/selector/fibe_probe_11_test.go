package selector

import (
	"testing"
	"time"
)

// Зонд: probe_author ничего не написал — Sources не nil и пуст, Logs пуст.
func TestProbeSourcesNonNilWithoutProbes(t *testing.T) {
	repo, base := initFilterRepo(t)
	pm := plRun(t, repo, base, map[string]string{}, []string{clampPatch}, nil, 60*time.Second)
	if pm == nil {
		t.Fatal("матрица nil")
	}
	if pm.Sources == nil || len(pm.Sources) != 0 {
		t.Errorf("Sources должен быть не nil и пуст: %#v", pm.Sources)
	}
	if len(pm.Logs) != 0 {
		t.Errorf("Logs должен быть пуст: %v", pm.Logs)
	}
}
