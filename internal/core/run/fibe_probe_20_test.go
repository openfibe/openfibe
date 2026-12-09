package run

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Зонд: localCandidates отбирает по семейству локального автора, а не по полосе, и сохраняет порядок.
func TestProbeLocalCandidatesByFamily(t *testing.T) {
	in := []swarm.CandidateResult{
		{Index: 1, Lane: config.LanePaid, Family: "Qwen "},
		{Index: 2, Lane: config.LaneFree, Family: "claude"},
		{Index: 3, Lane: config.LaneFree, Family: "qwen"},
	}
	got := localCandidates(in, "qwen")
	if len(got) != 2 || got[0].Index != 1 || got[1].Index != 3 {
		t.Fatalf("%+v", got)
	}
	if len(in) != 3 {
		t.Fatalf("входной срез изменён")
	}
	if len(localCandidates(nil, "qwen")) != 0 {
		t.Fatal("nil")
	}
	if len(localCandidates(in[1:2], "qwen")) != 0 {
		t.Fatal("только платный")
	}
}

// Зонд: greenPaidCandidate — первый зелёный платный без DQ и с патчем.
func TestProbeGreenPaidCandidateConditions(t *testing.T) {
	paid := func(i int, mod func(*swarm.CandidateResult)) swarm.CandidateResult {
		c := swarm.CandidateResult{Index: i, Lane: config.LanePaid, Family: "claude", GatePassed: true, Patch: "diff"}
		if mod != nil {
			mod(&c)
		}
		return c
	}
	local := swarm.CandidateResult{Index: 1, Lane: config.LaneFree, Family: "qwen", GatePassed: true, Patch: "diff"}
	if _, ok := greenPaidCandidate([]swarm.CandidateResult{local}, "qwen"); ok {
		t.Fatal("локальный не платный")
	}
	wrongLane := local
	wrongLane.Lane = config.LanePaid
	if _, ok := greenPaidCandidate([]swarm.CandidateResult{wrongLane}, "qwen"); ok {
		t.Fatal("локальный с полосой paid не платный")
	}
	free := paid(7, func(c *swarm.CandidateResult) { c.Lane = config.LaneFree })
	if c, ok := greenPaidCandidate([]swarm.CandidateResult{local, free}, "qwen"); !ok || c.Index != 7 {
		t.Fatalf("платный узнаётся по семейству, а не по полосе: %+v %v", c, ok)
	}
	if _, ok := greenPaidCandidate(nil, "qwen"); ok {
		t.Fatal("пусто")
	}
	bad := []swarm.CandidateResult{
		local,
		paid(2, func(c *swarm.CandidateResult) { c.GatePassed = false }),
		paid(3, func(c *swarm.CandidateResult) { c.DQ = gate.DQReason("tampered") }),
		paid(4, func(c *swarm.CandidateResult) { c.Patch = "" }),
	}
	if c, ok := greenPaidCandidate(bad, "qwen"); ok {
		t.Fatalf("не должен брать: %+v", c)
	}
	good := append(bad, paid(5, nil), paid(6, nil))
	c, ok := greenPaidCandidate(good, "qwen")
	if !ok || c.Index != 5 {
		t.Fatalf("ожидали первого зелёного #5: %+v %v", c, ok)
	}
}
