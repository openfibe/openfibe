package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Зонд: сбои c1.patch и repair1.patch (на их месте — непустые каталоги) оба попадают в ошибку
// сохранения и не прерывают его: остальные файлы и report.json записаны.
func TestProbeSaveArtifactsCollectsCandidateAndRepairFailures(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	for _, n := range []string{"c1.patch", "repair1.patch"} {
		if err := os.MkdirAll(filepath.Join(dir, n, "x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	rep := &RunReport{
		RunDir:     dir,
		Candidates: []swarm.CandidateResult{{Index: 1, Patch: "P1", GateOutput: "G1"}, {Index: 2, Patch: "P2", GateOutput: "G2"}},
		Repair:     &swarm.CandidateResult{Index: 1, Patch: "R", GateOutput: "RG"},
		Escalation: &swarm.CandidateResult{Index: 1, Patch: "E", GateOutput: "EG"},
	}
	err := saveArtifacts(rep)
	if err == nil {
		t.Fatal("ожидали ошибку сохранения")
	}
	for _, n := range []string{"c1.patch", "repair1.patch"} {
		if !strings.Contains(err.Error(), n) {
			t.Errorf("ошибка не называет %s: %v", n, err)
		}
		if _, e := os.Stat(filepath.Join(dir, n, "x")); e != nil {
			t.Errorf("каталог на месте %s тронут: %v", n, e)
		}
	}
	want := map[string]string{"c2.patch": "P2", "c1.gate.log": "G1", "repair1.gate.log": "RG", "escalate.patch": "E"}
	for n, w := range want {
		if b, e := os.ReadFile(filepath.Join(dir, n)); e != nil || string(b) != w {
			t.Errorf("%s: %q %v", n, b, e)
		}
	}
	if _, e := os.Stat(filepath.Join(dir, "report.json")); e != nil {
		t.Errorf("report.json должен быть записан: %v", e)
	}
}
