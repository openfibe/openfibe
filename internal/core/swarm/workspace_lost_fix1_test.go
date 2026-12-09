package swarm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
)

// Замороженный тест круга fix1 change'а workspace-boundaries (ревью cf828fe): кандидат,
// подменивший .git изолированного снимка, дисквалифицируется один, рой идёт дальше.
func TestSwarmSnapshotForgedGitDisqualifiesCandidate(t *testing.T) {
	for name, forge := range map[string]func(root, git string) error{
		"ссылка на .git пользователя": func(root, git string) error { return os.Symlink(filepath.Join(root, ".git"), git) },
		"пустой каталог":              func(_, git string) error { return os.Mkdir(git, 0o755) },
	} {
		t.Run(name, func(t *testing.T) {
			repo, baseSHA, manifest := initSwarmRepo(t)
			index := filepath.Join(repo.Root, ".git", "index")
			before, err := os.ReadFile(index)
			if err != nil {
				t.Fatal(err)
			}
			ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				if err := staintFix(req); err != nil || !strings.Contains(req.SystemAppend, "surgical") {
					return executor.ExecResult{}, err
				}
				git := filepath.Join(req.WorkDir, ".git")
				if err := os.RemoveAll(git); err != nil {
					return executor.ExecResult{}, err
				}
				return executor.ExecResult{}, forge(repo.Root, git)
			}}
			opts := staintOpts(baseSHA, manifest, nil, "forged-snap")
			opts.IsolatedSnapshot = true
			res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), opts)
			if err != nil {
				t.Fatalf("подмена .git одного кандидата не должна ронять рой: %v", err)
			}
			if len(res) != 2 || res[0].DQ != gate.DQWorkspaceLost || res[0].GatePassed {
				t.Fatalf("c1 должен получить DQ_WORKSPACE_LOST: %+v", res)
			}
			if res[1].DQ != "" || !res[1].GatePassed || !strings.Contains(res[1].Patch, "return a + b") {
				t.Fatalf("c2 должен остаться зелёным: %+v", res[1])
			}
			after, err := os.ReadFile(index)
			if err != nil || string(after) != string(before) {
				t.Fatalf("индекс пользователя изменён (%v)", err)
			}
		})
	}
}
