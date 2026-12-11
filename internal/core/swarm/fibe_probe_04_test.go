package swarm_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

var cyr04 = regexp.MustCompile(`[\x{0400}-\x{04FF}]`)

// Зонд: ракурсы — английские, начинаются с «Angle <имя>:», дословно по таблице; неизвестный — пустая строка.
func TestProbe04LensInstructionsEnglish(t *testing.T) {
	want := map[swarm.Lens]string{
		swarm.LensSurgical: "Angle surgical: make a minimal, surgically precise change exactly at the point of the defect, without needless restructuring of the surrounding code.",
		swarm.LensContract: "Angle contract: first read the calling code, the neighboring packages, AGENTS.md and the domain invariants of state and channels; check every entry point of the entity you change, and only then make the change.",
		swarm.LensBoundary: "Angle boundary: check boundary modes and failures: the order of context.WithTimeout/cancel, independence from the order of elements in collections, overflows, empty and unconfirmed states.",
	}
	for l, w := range want {
		got := swarm.LensInstruction(l)
		if got != w {
			t.Errorf("lens %s:\n got %q\nwant %q", l, got, w)
		}
		if cyr04.MatchString(got) {
			t.Errorf("lens %s contains Cyrillic", l)
		}
		if !strings.HasPrefix(got, "Angle "+string(l)+":") {
			t.Errorf("lens %s: bad prefix %q", l, got)
		}
	}
	if got := swarm.LensInstruction(swarm.Lens("nope")); got != "" {
		t.Errorf("unknown lens: %q", got)
	}
}
