package swarm_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Зонд: CandidateResult сериализует исполнителя под ключом executor.
func TestProbeCandidateResultExecutorJSON(t *testing.T) {
	raw, err := json.Marshal(swarm.CandidateResult{Executor: "native"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"executor":"native"`) {
		t.Fatalf("JSON: %s", raw)
	}
	var back swarm.CandidateResult
	if err := json.Unmarshal([]byte(`{"executor":"cli"}`), &back); err != nil || back.Executor != "cli" {
		t.Fatalf("разбор: %v %+v", err, back)
	}
}
