package swarm_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Проба: GateInterrupted сериализуется как gate_interrupted и опускается при false.
func TestProbeGateInterruptedJSON(t *testing.T) {
	b, err := json.Marshal(swarm.CandidateResult{Index: 1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "gate_interrupted") {
		t.Fatalf("false должно опускаться: %s", b)
	}
	b, _ = json.Marshal(swarm.CandidateResult{Index: 1, GateInterrupted: true})
	if !strings.Contains(string(b), `"gate_interrupted":true`) {
		t.Fatalf("нет поля: %s", b)
	}
	var back swarm.CandidateResult
	if err := json.Unmarshal(b, &back); err != nil || !back.GateInterrupted {
		t.Fatalf("round-trip: %v %+v", err, back)
	}
}
