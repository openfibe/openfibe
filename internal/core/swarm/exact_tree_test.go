package swarm

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Замороженный тест change'а exact-candidate-tree: дожим не теряет правок
// победителя, которые git add -A по файлам копии не видит.

func etGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestRepairKeepsWholeSeedPatch(t *testing.T) {
	for name, isolated := range map[string]bool{"linked": false, "snapshot": true} {
		t.Run(name, func(t *testing.T) {
			repo, _, manifest := initSwarmRepo(t)
			if err := os.WriteFile(filepath.Join(repo.Root, ".gitignore"), []byte("*.gen\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			etGit(t, repo.Root, "add", ".gitignore")
			etGit(t, repo.Root, "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("1", 40)+",lib")
			etGit(t, repo.Root, "commit", "-qm", "подмодуль")
			base := etGit(t, repo.Root, "rev-parse", "HEAD")

			// Патч победителя: сдвиг подмодуля и новый файл под .gitignore.
			ctx := context.Background()
			ws, err := repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: "seed", Name: "winner", BaseCommit: base})
			if err != nil {
				t.Fatal(err)
			}
			etGit(t, ws.Path, "update-index", "--cacheinfo", "160000,"+strings.Repeat("2", 40)+",lib")
			if err := os.WriteFile(filepath.Join(ws.Path, "new.gen"), []byte("new\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			etGit(t, ws.Path, "add", "-f", "new.gen")
			seed, err := ws.Diff(ctx)
			if err != nil {
				t.Fatal(err)
			}

			ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				if got, err := os.ReadFile(filepath.Join(req.WorkDir, "new.gen")); err != nil || string(got) != "new\n" {
					t.Errorf("new.gen в копии дожима: %q, %v", got, err)
				}
				return executor.ExecResult{Turns: 1}, staintFix(req)
			}}
			opts := staintOpts(base, manifest, nil, "seed")
			opts.IsolatedSnapshot = isolated
			res, err := NewRunner(repo, ex).RunRepair(ctx, RepairOptions{Base: opts, SeedPatch: seed.Patch, Feedback: "почини"})
			if err != nil {
				t.Fatal(err)
			}
			if !res.GatePassed {
				t.Errorf("дожим должен быть зелёным: %+v", res)
			}
			for _, want := range []string{"+Subproject commit " + strings.Repeat("2", 40), "diff --git a/new.gen b/new.gen", "return a + b"} {
				if !strings.Contains(res.Patch, want) {
					t.Errorf("в патче дожима нет %q:\n%s", want, res.Patch)
				}
			}
		})
	}
}
