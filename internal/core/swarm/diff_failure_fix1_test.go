package swarm

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
)

// Замороженные тесты change'а candidate-diff-failure, круг fix1 (ревью b39f611).

// dfChmodDirs ставит права каталогам дерева; недоступные пропускает.
func dfChmodDirs(root string, mode fs.FileMode) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.IsDir() {
			_ = os.Chmod(p, mode)
			if err != nil {
				dfChmodDirs(p, mode)
			}
		}
		return nil
	})
}

// Сценарий «Каталог с тестом закрыт».
func TestSwarmClosedFrozenDirKeepsOthers(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root входит в закрытый каталог")
	}
	repo, _, _ := initSwarmRepo(t)
	if err := os.Mkdir(filepath.Join(repo.Root, "testdata"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo.Root, "testdata", "in"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "testdata"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo.Root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	baseSHA, err := repo.ResolveRef(context.Background(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := gate.BuildManifest(repo.Root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dfChmodDirs(filepath.Join(repo.Root, ".fibe"), 0o755) })
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if err := staintFix(req); err != nil || !strings.Contains(req.SystemAppend, "surgical") {
			return executor.ExecResult{}, err
		}
		return executor.ExecResult{}, os.Chmod(filepath.Join(req.WorkDir, "testdata"), 0)
	}}
	res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), staintOpts(baseSHA, manifest, nil, "closed-dir"))
	if err != nil {
		t.Fatalf("закрытый каталог одного кандидата не должен ронять рой: %v", err)
	}
	if res[0].DQ != gate.DQTestTampered || !slices.Equal(res[0].TamperedFiles, []string{"testdata/in"}) {
		t.Fatalf("c1 должен получить DQ_TEST_TAMPERED: %+v", res[0])
	}
	if res[1].DQ != "" || !res[1].GatePassed {
		t.Fatalf("c2 должен остаться зелёным: %+v", res[1])
	}
}

// Сценарий «Замороженный файл без прав»: содержимое не тронуто, до чтения сверкой не доходит.
func TestSwarmUnreadableFrozenFileKeepsOthers(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root читает файл без прав")
	}
	res := dfSwarm(t, "closed-file", func(dir string) error {
		return os.Chmod(filepath.Join(dir, "calc_test.go"), 0)
	})
	if res[0].DQ == "" || res[0].GatePassed {
		t.Fatalf("c1 должен быть дисквалифицирован: %+v", res[0])
	}
}

// Сценарий «Сбой машины остаётся ошибкой роя»: иначе прогон дошёл бы до платной эскалации.
func TestSwarmMachineFailureIsError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	repo, baseSHA, manifest := initSwarmRepo(t)
	objects := filepath.Join(repo.Root, ".git", "objects")
	t.Cleanup(func() { dfChmodDirs(objects, 0o755) })
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if err := staintFix(req); err != nil {
			return executor.ExecResult{}, err
		}
		if strings.Contains(req.SystemAppend, "surgical") {
			dfChmodDirs(objects, 0o555)
		}
		return executor.ExecResult{}, nil
	}}
	opts := staintOpts(baseSHA, manifest, nil, "machine")
	opts.N, opts.OptimalJobs = 1, 1
	res, err := NewRunner(repo, ex).RunBestOfN(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "objects") {
		t.Fatalf("ожидали ошибку роя с ответом git, получили %v, %+v", err, res)
	}
}
