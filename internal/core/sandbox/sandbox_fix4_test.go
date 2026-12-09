package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// add-sandbox, правка по ревью a40d510 (I1): копию, которую не удалось увести
// в карантин, нельзя оставлять как есть — код в контейнере вызывает этот отказ
// сам (полный диск). Копия очищается на месте и закрывается правами 0000
// (design §13 шаг 3, «Увести не удалось»).

// svPerm возвращает права каталога.
func svPerm(t *testing.T, dir string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatalf("lstat %s: %v", dir, err)
	}
	return info.Mode().Perm()
}

// svLockParent отнимает право записи у родителя каталога команды: рядом с ним
// нельзя создать обёртку карантина, и сам каталог нельзя удалить.
func svLockParent(t *testing.T, w string) {
	t.Helper()
	if err := os.Chmod(filepath.Dir(w), 0o555); err != nil {
		t.Error(err)
	}
}

// Обёртку создать нельзя, удалить сам каталог нельзя: встроенная уборка
// удаляет содержимое, каталог закрывается правами 0000.
func TestSvNotMovedIsCleanedInPlaceAndLocked(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("суперпользователю права не мешают")
	}
	w := sqWorkdir(t)
	sfxWrite(t, filepath.Join(w, ".git"), "gitdir: /где-то\n")
	res, err := srRun(t, w, nil, func() (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "n", ".git", "config"), "[core]\n\tfsmonitor = touch /tmp/pwned\n")
		sfxWrite(t, filepath.Join(w, "n", "a.txt"), "payload")
		sfxWrite(t, filepath.Join(w, "fill.bin"), strings.Repeat("x", 4096))
		srReadOnly(t, filepath.Join(w, "n"))
		svLockParent(t, w)
		return proc.Result{ExitCode: 1}, errSqCommand
	})
	if !errors.Is(err, ErrTainted) || !errors.Is(err, errSqCommand) || res.ExitCode != 1 {
		t.Fatalf("нужны ошибка заражения, ошибка команды и её результат: %v %+v", err, res)
	}
	if !strings.Contains(err.Error(), "quarantine was not created: ") || !strings.Contains(err.Error(), "tainted copy remains: "+w) {
		t.Fatalf("ошибка должна назвать оставшуюся копию %s: %v", w, err)
	}
	if perm := svPerm(t, w); perm != 0 {
		t.Fatalf("оставшаяся копия должна быть закрыта правами 0000, а у неё %v", perm)
	}
	if chErr := os.Chmod(w, 0o700); chErr != nil {
		t.Fatal(chErr)
	}
	if names := srNames(t, w); len(names) != 0 {
		t.Fatalf("содержимое копии должно быть удалено на месте: %v", names)
	}
	if chErr := os.Chmod(filepath.Dir(w), 0o755); chErr != nil {
		t.Fatal(chErr)
	}
	if left := srHolders(t, w); len(left) != 0 {
		t.Fatalf("пустая обёртка не убрана: %v", left)
	}
}

// Уборка удалила копию целиком: ошибка не говорит, что копия осталась.
func TestSvNotMovedAndFullyRemovedSaysSo(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("суперпользователю права не мешают")
	}
	w := sqWorkdir(t)
	var asked []string
	_, err := srRun(t, w, func(dir string) error {
		asked = append(asked, dir)
		// Уборка сама возвращает право записи родителю и удаляет копию.
		if chErr := os.Chmod(filepath.Dir(dir), 0o755); chErr != nil {
			return chErr
		}
		return os.RemoveAll(dir)
	}, func() (proc.Result, error) {
		sfxWrite(t, filepath.Join(w, "n", ".git", "config"), "[core]\n")
		svLockParent(t, w)
		return proc.Result{}, nil
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("нужна ошибка заражения: %v", err)
	}
	if len(asked) != 1 || asked[0] != w {
		t.Fatalf("уборка должна получить путь копии %s один раз: %v", w, asked)
	}
	sqGone(t, w)
	if !strings.Contains(err.Error(), "quarantine was not created: ") || !strings.Contains(err.Error(), "tainted copy was removed in place") {
		t.Fatalf("ошибка должна сказать, что копия удалена на месте: %v", err)
	}
	if strings.Contains(err.Error(), "remains") {
		t.Fatalf("копии нет, а ошибка говорит, что она осталась: %v", err)
	}
}

// Ни увести, ни очистить: копия закрыта правами 0000, и git пользователя
// настройки её вложенного репозитория не исполняет.
func TestSvNotMovedNotCleanedIsLockedFromHostGit(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("суперпользователю права не мешают")
	}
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

	var asked []string
	_, err := srRun(t, w, func(dir string) error {
		asked = append(asked, dir)
		return errors.New("отказ уборки")
	}, func() (proc.Result, error) {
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
		svLockParent(t, w)
		return proc.Result{ExitCode: 1}, errSqCommand
	})
	if !errors.Is(err, ErrTainted) {
		t.Fatalf("нужна ошибка заражения: %v", err)
	}
	if len(asked) != 1 || asked[0] != w {
		t.Fatalf("уборка должна получить путь копии %s один раз: %v", w, asked)
	}
	if !strings.Contains(err.Error(), "tainted copy remains: "+w) {
		t.Fatalf("ошибка должна назвать оставшуюся копию %s: %v", w, err)
	}
	if perm := svPerm(t, w); perm != 0 {
		t.Fatalf("оставшаяся копия должна быть закрыта правами 0000, а у неё %v", perm)
	}

	// Пользователь вернул себе родительский каталог и работает в своём репозитории.
	if chErr := os.Chmod(filepath.Dir(w), 0o755); chErr != nil {
		t.Fatal(chErr)
	}
	srGit(t, repo, "add", "-A")
	srGit(t, repo, "status")
	srGit(t, repo, "diff")
	srGit(t, repo, "add", "-A")
	srGit(t, repo, "status", "--porcelain")
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("git пользователя исполнил core.fsmonitor оставшейся копии")
	}
	if staged := srGit(t, repo, "diff", "--cached", "--name-only"); strings.Contains(staged, "t-c1") {
		t.Fatalf("в индекс пользователя попало содержимое оставшейся копии:\n%s", staged)
	}
}
