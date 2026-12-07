package run_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

func TestProbeRepairErrorJSON(t *testing.T) {
	b, err := json.Marshal(run.RunReport{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "repair_error") {
		t.Fatalf("пустое поле должно опускаться: %s", b)
	}
	b, _ = json.Marshal(run.RunReport{RepairError: "обрыв"})
	if !strings.Contains(string(b), "\"repair_error\":\"обрыв\"") {
		t.Fatalf("тег repair_error: %s", b)
	}
	var back run.RunReport
	if err := json.Unmarshal(b, &back); err != nil || back.RepairError != "обрыв" {
		t.Fatalf("round-trip: %v %q", err, back.RepairError)
	}
}
