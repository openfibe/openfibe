package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func initTestRepo(t *testing.T) *Repo {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "test")
	runGit(t, dir, "config", "user.email", "test@local")

	writeTestFile(t, filepath.Join(dir, "go.mod"), "module example.com/demo\n\ngo 1.22\n")
	writeTestFile(t, filepath.Join(dir, "calc.go"), "package demo\n\nfunc Add(a, b int) int { return a - b }\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-qm", "initial")

	return NewRepo(dir)
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIsolatedSnapshotHidesFutureHistory(t *testing.T) {
	repo := initTestRepo(t)
	baseSHA := runGit(t, repo.Root, "rev-parse", "HEAD")

	// Создаём будущий коммит-секрет в ветке main.
	writeTestFile(t, filepath.Join(repo.Root, "calc.go"), "package demo\n\nfunc Add(a, b int) int { return a + b }\n")
	runGit(t, repo.Root, "add", "-A")
	runGit(t, repo.Root, "commit", "-qm", "secret future fix")

	ctx := context.Background()
	ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{
		TaskID:           "t1",
		Name:             "c1",
		BaseCommit:       baseSHA,
		IsolatedSnapshot: true,
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	defer func() { _ = ws.Cleanup(ctx) }()

	logOut := runGit(t, ws.Path, "log", "--all", "--oneline")
	if strings.Contains(logOut, "secret future fix") {
		t.Fatalf("изолированный снимок утёк в будущую историю: %s", logOut)
	}
	if lines := strings.Split(strings.TrimSpace(logOut), "\n"); len(lines) != 1 {
		t.Fatalf("в снимке должен быть ровно 1 коммит, получили: %s", logOut)
	}
}

func TestFrozenBaseAndResultBranchWithProbes(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	origHead := runGit(t, repo.Root, "rev-parse", "HEAD")

	// Новый незакоммиченный падающий тест в рабочем дереве (сценарий dogfooding).
	writeTestFile(t, filepath.Join(repo.Root, "calc_test.go"), "package demo\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) { if Add(2, 3) != 5 { t.Fatal(\"bad\") } }\n")

	baseSHA, frozenSHA, err := repo.PrepareFrozenBase(ctx, "task1", "HEAD", []string{"calc_test.go"})
	if err != nil {
		t.Fatalf("PrepareFrozenBase: %v", err)
	}
	if baseSHA != origHead || frozenSHA == baseSHA {
		t.Fatalf("ожидали новый синтетический frozenSHA поверх HEAD, получили base=%s frozen=%s", baseSHA, frozenSHA)
	}

	ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{
		TaskID:     "task1",
		Name:       "c1",
		BaseCommit: frozenSHA,
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	writeTestFile(t, filepath.Join(ws.Path, "calc.go"), "package demo\n\nfunc Add(a, b int) int { return a + b }\n")
	diff, err := ws.Diff(ctx)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if diff.DiffLines == 0 || len(diff.SourceFiles) != 1 || diff.SourceFiles[0] != "calc.go" {
		t.Fatalf("неожиданный Diff: %+v", diff)
	}
	if err := ws.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup: %v", err)
	}

	branch, commits, err := repo.CreateResultBranch(ctx, ResultBranchOptions{
		TaskID:      "task1",
		BaseCommit:  baseSHA,
		FrozenBase:  frozenSHA,
		WinnerPatch: diff.Patch,
		ProbeFiles: map[string][]byte{
			"fibe_probe_01_test.go": []byte("package demo_test\n"),
		},
	})
	if err != nil {
		t.Fatalf("CreateResultBranch: %v", err)
	}
	if branch != "fibe/task1" || commits != 2 {
		t.Fatalf("ожидали fibe/task1 с 2 коммитами, получили %s (%d)", branch, commits)
	}

	// HEAD пользователя не должен сдвинуться.
	if got := runGit(t, repo.Root, "rev-parse", "HEAD"); got != origHead {
		t.Fatalf("HEAD пользователя изменился: %s != %s", got, origHead)
	}
	// В коммите 1 должны присутствовать и calc_test.go (незакоммиченный замороженный тест), и calc.go.
	filesC1 := runGit(t, repo.Root, "show", "--name-only", "--format=", "fibe/task1~1")
	if !strings.Contains(filesC1, "calc_test.go") || !strings.Contains(filesC1, "calc.go") {
		t.Fatalf("коммит 1 обязан включать и замороженный тест, и фикс; получили:\n%s", filesC1)
	}
	// В коммите 2 — файл зонда.
	filesC2 := runGit(t, repo.Root, "show", "--name-only", "--format=", "fibe/task1")
	if !strings.Contains(filesC2, "fibe_probe_01_test.go") {
		t.Fatalf("коммит 2 обязан содержать зонд; получили:\n%s", filesC2)
	}

	// Повторное создание ветки с тем же TaskID должно завершаться ошибкой.
	if _, _, err := repo.CreateResultBranch(ctx, ResultBranchOptions{
		TaskID:      "task1",
		BaseCommit:  baseSHA,
		FrozenBase:  frozenSHA,
		WinnerPatch: diff.Patch,
	}); err == nil {
		t.Fatalf("ожидали ошибку коллизии имени ветки fibe/task1")
	}
}
