package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Предыдущий fibe select убит во время вызова судьи и оставил зарегистрированную рабочую копию
// .fibe/wt/<id>-judge: следующий fibe select доходит до судьи и завершается по его вердикту.
func TestSelectTaskAfterKilledSelectReachesJudge(t *testing.T) {
	cases := []struct {
		name      string
		taskID    string
		removeDir bool
	}{
		{"каталог судьи на месте", "sel-stale-a", false},
		{"каталог судьи удалён", "sel-stale-b", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repoDir := initDemoRepo(t)
			prev := runJudgeUnavailable(t, repoDir, tc.taskID)

			judgeWT := filepath.Join(repoDir, ".fibe", "wt", tc.taskID+"-judge")
			if err := os.MkdirAll(filepath.Dir(judgeWT), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("git", "worktree", "add", "-q", "--detach", judgeWT, prev.FrozenSHA)
			cmd.Dir = repoDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git worktree add: %v\n%s", err, out)
			}
			if tc.removeDir {
				if err := os.RemoveAll(judgeWT); err != nil {
					t.Fatal(err)
				}
			}

			ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
			rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, tc.taskID))
			if err != nil {
				t.Fatalf("оставшаяся рабочая копия судьи не должна мешать повторному выбору: %v", err)
			}
			if ex.judgeCalls != 1 {
				t.Fatalf("судья должен быть вызван ровно один раз, получили %d", ex.judgeCalls)
			}
			if rep.Status != StatusReadyForReview || rep.Branch != "fibe/"+tc.taskID || !branchExists(t, repoDir, rep.Branch) {
				t.Fatalf("ожидали READY_FOR_REVIEW с веткой fibe/%s, получили status=%s branch=%q error=%q", tc.taskID, rep.Status, rep.Branch, rep.Error)
			}
			if rep.PaidCalls != prev.PaidCalls+1 {
				t.Fatalf("ожидали PaidCalls=%d, получили %d", prev.PaidCalls+1, rep.PaidCalls)
			}
			if n := worktreeCount(t, repoDir); n != 1 {
				t.Fatalf("после fibe select не должно оставаться зарегистрированных рабочих копий, получили %d", n)
			}
		})
	}
}
