package chat_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/run"
)

// project-toolchain «Рой в монорепозитории»: без манифеста в корне, но с
// несколькими подпроектами рой доступен.
func TestChatSwarmMonorepo(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps())
	e, _ := swmNew(t, st, false)
	git := swmGit(e)
	git("rm", "-q", "--cached", "go.mod")
	for _, f := range []string{"frontend/package.json", "services/api/go.mod"} {
		p := filepath.Join(e.root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", f)
	}
	git("commit", "-qm", "mono")
	id := e.create()
	if why := e.open(id).Swarm.Unavailable; why != "" {
		t.Errorf("reason: %q", why)
	}
}

// gate-verification «Посторонние падения на базе»: итог роя говорит, что
// проверка падала до роя, и приводит её вывод.
func TestChatSwarmBaseCheckFailed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	id := e.create()
	g.set(func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusNeedsHuman, BaseCheckOutput: "FAIL db down"}, nil
	})
	r := swmPropose(e, id, "fix")
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	got := swmWaitRun(e, id, r.ID, history.RunFinished)
	if !strings.Contains(got.Error, "the project check already failed on the base commit before the swarm") || !strings.Contains(got.Error, "FAIL db down") {
		t.Fatalf("run error: %q", got.Error)
	}
	// Годный кандидат — без этой причины.
	g.set(func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusReadyForReview, BaseCheckOutput: "FAIL db down"}, nil
	})
	r2 := swmPropose(e, id, "fix 2")
	e.must(e.svc.ConfirmSwarm(ctx, id, r2.ID))
	if got := swmWaitRun(e, id, r2.ID, history.RunFinished); got.Error != "" {
		t.Fatalf("ready run error: %q", got.Error)
	}
}
