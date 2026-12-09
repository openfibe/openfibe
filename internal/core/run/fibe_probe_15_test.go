package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Зонд: кандидат с пустыми RawOutput и FullOutput не создаёт ни cN.raw.json, ни cN.full.json;
// непустой FullOutput пишется независимо от RawOutput.
func TestProbeFullTranscriptEmptyAndFullOnly(t *testing.T) {
	rep := &RunReport{RunDir: t.TempDir(), Candidates: []swarm.CandidateResult{
		{Index: 1},
		{Index: 2, FullOutput: []byte("полный")},
	}}
	if err := saveArtifacts(rep); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"c1.full.json", "c1.raw.json", "c2.raw.json"} {
		if _, err := os.Stat(filepath.Join(rep.RunDir, n)); !os.IsNotExist(err) {
			t.Errorf("%s не должен существовать (err=%v)", n, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(rep.RunDir, "c2.full.json"))
	if err != nil || string(b) != "полный" {
		t.Fatalf("c2.full.json: %q, %v", b, err)
	}
}
