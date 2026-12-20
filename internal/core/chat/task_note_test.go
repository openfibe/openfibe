package chat_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

func TestTaskProgressHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, id := rvtEnv(t, chtText("done"), chtText("done"), chtText("done"), chtText("done"))
	git := func(a ...string) string { return readyGit(t, e.root, a...) }
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "base")
	stage := config.Stage{ID: "full", Command: []string{"go", "test", "./..."}}
	p := readyPolicy(stage, git("rev-parse", "HEAD"))
	task, err := e.store.CreateTask(ctx, id, "job", history.TaskPolicy{Profile: "local", Policy: readyJSON(t, p)})
	e.must(err)
	pass := readyPass(t, stage, readyCapture(t, e.root).Hash)
	pass.SessionID = id
	pass.TaskID = task.ID
	var prefix string
	for i, state := range []string{"cancelled", "timeout", "denied", "passed"} {
		a, err := e.store.StartStageAttempt(ctx, pass)
		e.must(err)
		e.must(e.store.FinishStageAttempt(ctx, id, a.ID, state, pass.Result))
		if i == 3 {
			e.write("a.go", "edit")
		}
		rvtTurn(e, id, i+1, "continue", 0)
		msgs := e.open(id).Messages
		if i == 0 {
			prefix = string(msgs[0].Content)
		}
		note := string(msgs[len(msgs)-2].Content)
		if string(msgs[0].Content) != prefix || !strings.Contains(note, "source: stage journal") || !strings.Contains(note, []string{"cancelled", "timed out", "permission", "inputs changed"}[i]) {
			t.Fatal(note)
		}
	}
	fork, err := e.svc.Fork(ctx, id, rvtUser(e, id, 2))
	e.must(err)
	r, err := e.svc.TaskReadiness(ctx, fork.ID)
	e.must(err)
	if r.Status != chat.Unassessed || r.TaskID != 0 {
		t.Fatal(r)
	}
}
