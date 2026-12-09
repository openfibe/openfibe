package swarm_test

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

func TestProbeCrossFamilyEnglish(t *testing.T) {
	err := swarm.ValidateCrossFamily("", "gpt", "judge")
	if err == nil || err.Error() != `Cross-Family Rule: model family is not set (author="", judge="gpt")` {
		t.Errorf("got %v", err)
	}
	err = swarm.ValidateCrossFamily(" Claude", "CLAUDE ", "judge")
	want := `Cross-Family Rule violation: role judge (family="claude") cannot check code of the same family (family="claude")`
	if err == nil || err.Error() != want {
		t.Errorf("got %v", err)
	}
	if err := swarm.ValidateCrossFamily("claude", "gpt", "judge"); err != nil {
		t.Errorf("unexpected %v", err)
	}
}
