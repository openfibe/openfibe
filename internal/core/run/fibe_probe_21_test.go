package run

import (
	"strings"
	"testing"
)

// Зонд: судья принял локального — платный зелёный не берётся, платный патч не виден судье и критику.
func TestProbeLocalWinnerBeatsGreenPaid(t *testing.T) {
	t.Parallel()
	e := &qcfExec{local: writeFix, paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("winner", "A")}
	rep, repoDir := qcfRun(t, e, "pr21-local", nil)
	if rep.Status != StatusReadyForReview || rep.WinnerIndex == 3 || rep.WinnerIndex == 0 {
		t.Fatalf("%s #%d (%s)", rep.Status, rep.WinnerIndex, rep.Error)
	}
	if strings.Contains(qcfBranchCalc(t, repoDir, "pr21-local"), qcfPaidMark) {
		t.Fatal("в ветке патч платного")
	}
	if rep.AuthorFamily == "claude" {
		t.Fatalf("автор — платное семейство: %q", rep.AuthorFamily)
	}
	if e.repairs != 0 || e.paidImpl != 1 || rep.Escalated {
		t.Fatalf("repair=%d paid=%d esc=%v", e.repairs, e.paidImpl, rep.Escalated)
	}
	if strings.Contains(e.criticPrompt, qcfPaidMark) {
		t.Fatal("критик увидел платный патч")
	}
	for _, p := range e.judgePrompts {
		if strings.Contains(p, qcfPaidMark) {
			t.Fatal("судья увидел платный патч")
		}
	}
	if rep.Judge == nil || rep.Judge.WinnerIndex == 3 {
		t.Fatalf("%+v", rep.Judge)
	}
}
