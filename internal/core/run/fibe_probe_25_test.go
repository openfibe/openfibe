package run

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Зонд: сравнение семейств — без учёта регистра и пробелов.
func TestProbeFamilyCaseSpaces(t *testing.T) {
	in := []swarm.CandidateResult{
		{Index: 1, Lane: config.LaneFree, Family: "  QWEN\t", GatePassed: true, Patch: "d"},
		{Index: 2, Lane: config.LanePaid, Family: "Claude ", GatePassed: true, Patch: "d"},
	}
	got := localCandidates(in, " qwen ")
	if len(got) != 1 || got[0].Index != 1 {
		t.Fatalf("%+v", got)
	}
	if c, ok := greenPaidCandidate(in, "QWEN"); !ok || c.Index != 2 {
		t.Fatalf("%+v %v", c, ok)
	}
	if _, ok := greenPaidCandidate(in[:1], "qwen"); ok {
		t.Fatal("того же семейства — не платный")
	}
	if !sameFamily(" Qwen", "qwen ") || sameFamily("qwen", "claude") {
		t.Fatal("sameFamily")
	}
}
