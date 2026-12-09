package selector_test

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

func TestProbeSelectCheapEnglish(t *testing.T) {
	_, err := selector.SelectCheap([]swarm.CandidateResult{{Index: 0, GatePassed: false}})
	if err == nil || err.Error() != "no green candidates" {
		t.Errorf("got %v", err)
	}
	v, err := selector.SelectCheap([]swarm.CandidateResult{
		{Index: 0, GatePassed: true, Patch: "+a", Lens: swarm.LensBoundary},
		{Index: 1, GatePassed: true, Patch: "+b", Lens: swarm.LensContract},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "--cheap mode (UNJUDGED): angle contract selected without calling the judge"
	if v.Summary != want {
		t.Errorf("got %q want %q", v.Summary, want)
	}
	if selector.ErrAgentUnavailable.Error() != "agent unavailable" {
		t.Errorf("sentinel text: %q", selector.ErrAgentUnavailable)
	}
}
