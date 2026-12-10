package selector

import (
	"testing"
	"time"
)

// Зонд: зонд, прошедший на всех кандидатах, попадает в Sources, но не в Logs.
func TestProbeLogsEmptyForPassingCells(t *testing.T) {
	repo, base := initFilterRepo(t)
	const rel = "fibe_probe_01_test.go"
	pm := plRun(t, repo, base, map[string]string{rel: filterPassProbe}, []string{clampPatch, clampPatch}, nil, 60*time.Second)
	if string(pm.Sources[rel]) != filterPassProbe {
		t.Errorf("Sources[%s]: %q", rel, pm.Sources[rel])
	}
	for c, r := range pm.Results[rel] {
		if r != "pass" {
			t.Fatalf("c%d: %s", c, r)
		}
	}
	for c, l := range pm.Logs[rel] {
		t.Errorf("у пройденной ячейки c%d не должно быть лога: %q", c, l)
	}
}
