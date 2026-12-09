package sandbox

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// add-sandbox, правка по ревью 1c143e8 (I1): остаток карантина не должен быть
// опасен для git пользователя — каталог уводится внутрь обёртки с каталогом
// .git, перед удалением каталогам возвращаются права (design §13 шаг 3).

// srHolders возвращает обёртки карантина рядом с каталогом команды.
func srHolders(t *testing.T, w string) []string {
	t.Helper()
	m, err := filepath.Glob(w + ".tainted-*")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// srReadOnly снимает право записи со всего дерева, как chmod -R a-w.
func srReadOnly(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		return os.Chmod(p, info.Mode().Perm()&^0o222)
	})
	if err != nil {
		t.Errorf("снятие прав записи с %s: %v", root, err)
	}
}

// srNames возвращает имена записей каталога.
func srNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("чтение %s: %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// srRun запускает Container.Run с подменённой уборкой карантина (nil — встроенная).
func srRun(t *testing.T, w string, remove func(string) error, run func() (proc.Result, error)) (proc.Result, error) {
	t.Helper()
	stub := &sbxStub{run: func(context.Context, []string) (proc.Result, error) { return run() }}
	opts := sbxOptions(stub)
	opts.RemoveQuarantine = remove
	return sbxNew(t, opts).Run(context.Background(), w, "sh", "-c", "go test ./...")
}

// srGit запускает git на машине теста без пользовательских настроек.
func srGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Logf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// Обход ревью 1c143e8: вложенный репозиторий без права записи (chmod -R a-w)
// и корень копии без права записи. Встроенная уборка возвращает права и
// удаляет карантин целиком.
func TestSrReadOnlyNestedRepoLeavesNothing(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("суперпользователю права не мешают")
	}
	w := sqWorkdir(t)
	sfxWrite(t, filepath.Join(w, ".git"), "gitdir: /где-то\n")
	res, err := srRun(t, w, nil, func() (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "n", ".git", "config"), "[core]\n\tfsmonitor = touch /tmp/pwned\n")
		sfxWrite(t, filepath.Join(w, "n", "a.txt"), "payload")
		srReadOnly(t, filepath.Join(w, "n"))
		sfxWrite(t, filepath.Join(w, "z", "f.txt"), "x")
		if chErr := os.Chmod(filepath.Join(w, "z"), 0); chErr != nil {
			t.Error(chErr)
		}
		if chErr := os.Chmod(w, 0o555); chErr != nil {
			t.Error(chErr)
		}
		return proc.Result{ExitCode: 1}, errSqCommand
	})
	if !errors.Is(err, ErrTainted) || !errors.Is(err, errSqCommand) {
		t.Fatalf("нужны ошибка заражения и ошибка команды: %v", err)
	}
	if res.ExitCode != 1 {
		t.Fatalf("результат команды изменён: %+v", res)
	}
	sqGone(t, w)
	if left := srHolders(t, w); len(left) != 0 {
		t.Fatalf("карантин не удалён: %v", left)
	}
	if strings.Contains(err.Error(), "остаток карантина") {
		t.Fatalf("остатка нет, а ошибка о нём говорит: %v", err)
	}
}

// Уборка не ходит по ссылкам: цель ссылки вне копии не меняет прав и не удаляется.
func TestSrCleanupDoesNotFollowSymlinks(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("суперпользователю права не мешают")
	}
	w := sqWorkdir(t)
	outside := filepath.Join(filepath.Dir(w), "outside")
	sfxWrite(t, filepath.Join(outside, "keep.txt"), "keep")
	if err := os.Chmod(outside, 0o555); err != nil {
		t.Fatal(err)
	}
	_, err := srRun(t, w, nil, func() (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "n", ".git", "config"), "[core]\n")
		if lnErr := os.Symlink(outside, filepath.Join(w, "n", "link")); lnErr != nil {
			t.Error(lnErr)
		}
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("нужна ошибка заражения: %v", err)
	}
	if left := srHolders(t, w); len(left) != 0 {
		t.Fatalf("карантин не удалён: %v", left)
	}
	info, statErr := os.Lstat(outside)
	if statErr != nil || info.Mode().Perm() != 0o555 {
		t.Fatalf("уборка тронула цель ссылки: %v, права %v", statErr, info)
	}
	if !sfxExists(filepath.Join(outside, "keep.txt")) {
		t.Fatal("уборка удалила файл по ссылке")
	}
}

// Карантин не удалился: остаток лежит внутри каталога .git обёртки, а ошибка
// заражения называет путь обёртки.
func TestSrLeftoverIsWrappedAndNamed(t *testing.T) {
	w := sqWorkdir(t)
	var asked []string
	_, err := srRun(t, w, func(holder string) error {
		asked = append(asked, holder)
		return errors.New("отказ уборки")
	}, func() (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "n", ".git", "config"), "[core]\n")
		sfxWrite(t, filepath.Join(w, "calc.go"), "package demo\n")
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("нужна ошибка заражения: %v", err)
	}
	sqGone(t, w)
	left := srHolders(t, w)
	if len(left) != 1 {
		t.Fatalf("ожидалась одна обёртка карантина: %v", left)
	}
	holder := left[0]
	if len(asked) != 1 || asked[0] != holder {
		t.Fatalf("уборка должна получить путь обёртки %s один раз: %v", holder, asked)
	}
	if !strings.Contains(err.Error(), "остаток карантина: "+holder) {
		t.Fatalf("ошибка заражения должна назвать остаток %s: %v", holder, err)
	}
	if names := srNames(t, holder); len(names) != 1 || names[0] != ".git" {
		t.Fatalf("в обёртке должен быть только каталог .git: %v", names)
	}
	if names := srNames(t, filepath.Join(holder, ".git")); len(names) != 1 || names[0] != "wt" {
		t.Fatalf("в .git обёртки должен быть только wt: %v", names)
	}
	for _, p := range []string{"n/.git/config", "calc.go"} {
		if !sfxExists(filepath.Join(holder, ".git", "wt", filepath.FromSlash(p))) {
			t.Fatalf("содержимое копии должно лежать в .git/wt обёртки: нет %s", p)
		}
	}
}

// Остаток в рабочем дереве пользователя: git add -A и git status владельца
// не исполняют настройки вложенного репозитория остатка и не берут его в индекс.
func TestSrLeftoverInvisibleToHostGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("нет git")
	}
	base := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if d != nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	repo := filepath.Join(base, "repo")
	sfxWrite(t, filepath.Join(repo, "a.txt"), "a\n")
	srGit(t, repo, "init", "-q", ".")
	srGit(t, repo, "add", "a.txt")
	srGit(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "init")
	w := filepath.Join(repo, ".fibe", "wt", "t-c1")
	sfxWrite(t, filepath.Join(w, "calc.go"), "package demo\n")
	marker := filepath.Join(base, "PWNED")

	_, err := srRun(t, w, func(string) error { return errors.New("отказ уборки") }, func() (proc.Result, error) {
		n := filepath.Join(w, "n")
		if mkErr := os.Mkdir(n, 0o755); mkErr != nil {
			t.Error(mkErr)
		}
		srGit(t, n, "init", "-q", ".")
		srGit(t, n, "-c", "user.name=a", "-c", "user.email=a@example.invalid", "commit", "-q", "--allow-empty", "-m", "x")
		cfg := filepath.Join(n, ".git", "config")
		old, rdErr := os.ReadFile(cfg)
		if rdErr != nil {
			t.Error(rdErr)
		}
		sfxWrite(t, cfg, string(old)+"[core]\n\tfsmonitor = \"touch "+marker+"; false\"\n")
		srReadOnly(t, n)
		return proc.Result{ExitCode: 1}, errSqCommand
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("нужна ошибка заражения: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(repo, ".fibe", "wt", "*.tainted-*")); len(left) != 1 {
		t.Fatalf("уборка отказала — остаток должен быть один: %v", left)
	}

	// Действия пользователя в своём репозитории.
	srGit(t, repo, "add", "-A")
	srGit(t, repo, "status")
	srGit(t, repo, "diff")
	srGit(t, repo, "add", "-A")
	status := srGit(t, repo, "status", "--porcelain")
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("git пользователя исполнил core.fsmonitor остатка карантина")
	}
	if strings.TrimSpace(status) != "" {
		t.Fatalf("в индекс пользователя попало содержимое остатка:\n%s", status)
	}
}

// Обёртку создать нельзя: ошибка заражения называет оставшуюся копию.
func TestSrHolderCannotBeCreatedNamesDir(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("суперпользователю права не мешают")
	}
	w := sqWorkdir(t)
	_, err := srRun(t, w, nil, func() (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "n", ".git", "config"), "[core]\n")
		if chErr := os.Chmod(filepath.Dir(w), 0o555); chErr != nil {
			t.Error(chErr)
		}
		return proc.Result{ExitCode: 1}, errSqCommand
	})
	if !errors.Is(err, ErrTainted) || !errors.Is(err, errSqCommand) {
		t.Fatalf("нужны ошибка заражения и ошибка команды: %v", err)
	}
	if !strings.Contains(err.Error(), "заражённая копия осталась: "+w) {
		t.Fatalf("ошибка должна назвать оставшуюся копию %s: %v", w, err)
	}
	if _, statErr := os.Lstat(w); statErr != nil {
		t.Fatalf("копию увести было нельзя, она должна остаться на месте: %v", statErr)
	}
	if left := srHolders(t, w); len(left) != 0 {
		t.Fatalf("пустая обёртка не убрана: %v", left)
	}
}

// Чистая команда: обёртки нет, уборка не вызывается.
func TestSrCleanCommandCreatesNoHolder(t *testing.T) {
	w := sqWorkdir(t)
	sfxWrite(t, filepath.Join(w, "sub", ".git", "config"), "[core]\n")
	called := false
	_, err := srRun(t, w, func(string) error { called = true; return nil }, func() (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "out.txt"), "x")
		return proc.Result{}, nil
	})
	if err != nil {
		t.Fatalf("чистая команда вернула ошибку: %v", err)
	}
	if called {
		t.Fatal("уборка карантина вызвана для чистой команды")
	}
	if left := srHolders(t, w); len(left) != 0 {
		t.Fatalf("у чистой команды появилась обёртка карантина: %v", left)
	}
	if !sfxExists(filepath.Join(w, "out.txt")) {
		t.Fatal("каталог чистой команды изменён")
	}
}
