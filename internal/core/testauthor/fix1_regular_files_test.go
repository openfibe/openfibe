package testauthor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// add-test-author fix1: учитываются только обычные файлы — символическая ссылка
// или каталог по новому пути отбрасываются, содержимое цели ссылки не читается.

const secretText = "TOP-SECRET-KEY-do-not-commit"

// secretFile — файл хоста вне репозитория, на который агент может сослаться.
func secretFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "id_secret")
	if err := os.WriteFile(p, []byte(secretText+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// linker — стаб агента: создаёт символические ссылки links (путь -> цель) и обычные файлы files.
func linker(t *testing.T, links map[string]string, files map[string]string) *stubExec {
	return &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		for rel, target := range links {
			p := filepath.Join(req.WorkDir, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.Symlink(target, p); err != nil {
				t.Errorf("создание ссылки %s: %v", rel, err)
			}
		}
		for rel, content := range files {
			writeFile(t, filepath.Join(req.WorkDir, filepath.FromSlash(rel)), content)
		}
		return executor.ExecResult{}, nil
	}}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestRunSymlinkTestOnlyIsRejected(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := linker(t, map[string]string{"x_test.go": secretFile(t)}, nil)
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-link1", goGate))
	if err != nil {
		t.Fatalf("ссылка вместо теста — не системная ошибка: %v", err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "новых тестов нет") {
		t.Fatalf("единственная «тестовая» ссылка не учитывается — отказ «новых тестов нет», получили accepted=%v failure=%q", a.Accepted, a.Failure)
	}
	if contains(a.Files, "x_test.go") || !contains(a.IgnoredFiles, "x_test.go") {
		t.Fatalf("ссылка x_test.go должна быть среди отброшенных: Files=%v IgnoredFiles=%v", a.Files, a.IgnoredFiles)
	}
	if strings.Contains(a.Patch, secretText) || strings.Contains(a.GateOutput, secretText) {
		t.Fatalf("содержимое цели ссылки не должно читаться")
	}
	assertNoWorkspaces(t, repoDir, "ta-link1")
}

func TestRunSymlinkBesideRealTestDoesNotLeakSecret(t *testing.T) {
	repoDir, base := initRepo(t)
	secret := secretFile(t)
	ex := linker(t,
		map[string]string{"x_test.go": secret, "testdata/key.txt": secret},
		map[string]string{"calc_ta_test.go": redTest},
	)
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-link2", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !a.Accepted {
		t.Fatalf("настоящий красный тест рядом со ссылками — попытка принята, failure=%q", a.Failure)
	}
	if !reflect.DeepEqual(a.Files, []string{"calc_ta_test.go"}) {
		t.Fatalf("Files = %v, ожидали только настоящий тест", a.Files)
	}
	for _, p := range []string{"x_test.go", "testdata/key.txt"} {
		if !contains(a.IgnoredFiles, p) {
			t.Fatalf("ссылка %s должна быть среди отброшенных: %v", p, a.IgnoredFiles)
		}
	}
	if strings.Contains(a.Patch, secretText) {
		t.Fatalf("секрет попал в Patch")
	}
	if names := gitIn(t, repoDir, "diff", "--name-only", base, a.CommitSHA); names != "calc_ta_test.go" {
		t.Fatalf("коммит тестов должен содержать только настоящий тест, содержит:\n%s", names)
	}
	if out := gitIn(t, repoDir, "show", a.CommitSHA); strings.Contains(out, secretText) {
		t.Fatalf("секрет попал в коммит тестов")
	}
	assertNoWorkspaces(t, repoDir, "ta-link2")
}

func TestRunSymlinkToDirInTestdataIgnored(t *testing.T) {
	repoDir, base := initRepo(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "inner.txt"), secretText)
	ex := linker(t, map[string]string{"testdata/dir": dir}, map[string]string{"calc_ta_test.go": redTest})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-link3", goGate))
	if err != nil {
		t.Fatalf("ссылка на каталог в testdata/ — не системная ошибка: %v", err)
	}
	if !a.Accepted || !contains(a.IgnoredFiles, "testdata/dir") || contains(a.Files, "testdata/dir") {
		t.Fatalf("ссылка на каталог отбрасывается, попытка принята: accepted=%v failure=%q Files=%v IgnoredFiles=%v", a.Accepted, a.Failure, a.Files, a.IgnoredFiles)
	}
	if out := gitIn(t, repoDir, "show", a.CommitSHA); strings.Contains(out, secretText) {
		t.Fatalf("содержимое каталога по ссылке попало в коммит тестов")
	}
}

func TestRunNestedRepoInTestdataIgnored(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		nested := filepath.Join(req.WorkDir, "testdata", "nested")
		writeFile(t, filepath.Join(nested, "f.txt"), "x\n")
		for _, args := range [][]string{
			{"init", "-q", "-b", "main"},
			{"-c", "user.name=t", "-c", "user.email=t@l", "add", "-A"},
			{"-c", "user.name=t", "-c", "user.email=t@l", "commit", "-qm", "nested"},
		} {
			cmd := exec.Command("git", args...)
			cmd.Dir = nested
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("git %v: %v\n%s", args, err, out)
			}
		}
		writeFile(t, filepath.Join(req.WorkDir, "calc_ta_test.go"), redTest)
		return executor.ExecResult{}, nil
	}}
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-nested", goGate))
	if err != nil {
		t.Fatalf("вложенный git-репозиторий в testdata/ — не системная ошибка: %v", err)
	}
	if !a.Accepted || contains(a.Files, "testdata/nested") {
		t.Fatalf("вложенный репозиторий отбрасывается, попытка принята: accepted=%v failure=%q Files=%v", a.Accepted, a.Failure, a.Files)
	}
	if !reflect.DeepEqual(a.Files, []string{"calc_ta_test.go"}) {
		t.Fatalf("Files = %v", a.Files)
	}
	assertNoWorkspaces(t, repoDir, "ta-nested")
}

// Отказ на гейте сохраняет Patch: в test_author<N>.patch виден тест, который не упал.
func TestRunGateRejectedKeepsPatch(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{
		"sub_more_test.go": "package demo\n\nimport \"testing\"\n\nfunc TestSubMore(t *testing.T) { if Sub(9, 4) != 5 { t.Fatal(\"sub\") } }\n",
	}, executor.ExecResult{})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-keep", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "не падают") {
		t.Fatalf("зелёный тест — отказ, получили accepted=%v failure=%q", a.Accepted, a.Failure)
	}
	if a.CommitSHA != "" {
		t.Fatalf("у отклонённой попытки CommitSHA пуст: %q", a.CommitSHA)
	}
	if !strings.Contains(a.Patch, "sub_more_test.go") || !strings.Contains(a.Patch, "TestSubMore") {
		t.Fatalf("Patch отклонённой на гейте попытки должен содержать её тест:\n%q", a.Patch)
	}
}

// Отказ до коммита (нет новых тестов) — Patch пуст.
func TestRunEarlyRejectHasEmptyPatch(t *testing.T) {
	repoDir, base := initRepo(t)
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), writer(map[string]string{"helper.go": "package demo\n"}, executor.ExecResult{}), opts(repoDir, base, "ta-early", goGate))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if a.Accepted || a.Patch != "" {
		t.Fatalf("отказ до коммита — Patch пуст: accepted=%v patch=%q", a.Accepted, a.Patch)
	}
}
