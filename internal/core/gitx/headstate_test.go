package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hsRepo — репозиторий в t.TempDir() с одним коммитом в ветке main
// (настройки user.name/email заданы) и отслеживаемым файлом f.
func hsRepo(t *testing.T) (string, *Repo) {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "test")
	runGit(t, dir, "config", "user.email", "test@local")
	writeTestFile(t, filepath.Join(dir, "f"), "content\n")
	runGit(t, dir, "add", "f")
	runGit(t, dir, "commit", "-qm", "initial")
	return dir, NewRepo(dir)
}

// Сценарий «чистый репозиторий»: HEAD на main, состояние без изменений.
func TestHeadStateCleanRepo(t *testing.T) {
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	dir, repo := hsRepo(t)
	want := runGit(t, dir, "rev-parse", "--short", "HEAD")

	st, err := repo.HeadState(context.Background())
	if err != nil {
		t.Fatalf("HeadState: %v", err)
	}
	if st.Unborn || st.Detached {
		t.Errorf("чистый репозиторий: Unborn=%v Detached=%v, ожидали оба false", st.Unborn, st.Detached)
	}
	if st.Branch != "main" {
		t.Errorf("Branch=%q, ожидали %q", st.Branch, "main")
	}
	if st.ShortSHA != want {
		t.Errorf("ShortSHA=%q, ожидали %q", st.ShortSHA, want)
	}
	if st.Changes != 0 || st.Tracked != 0 {
		t.Errorf("Changes=%d Tracked=%d, ожидали 0 и 0", st.Changes, st.Tracked)
	}
}

// Сценарий «изменения в рабочем дереве»: изменённый отслеживаемый файл,
// новый файл и новый каталог с двумя файлами — 3 записи, 1 отслеживаемая.
// Настройка status.showUntrackedFiles не влияет (флаг задан явно).
func TestHeadStateChanges(t *testing.T) {
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	dir, repo := hsRepo(t)
	writeTestFile(t, filepath.Join(dir, "f"), "modified\n")
	writeTestFile(t, filepath.Join(dir, "a.txt"), "a\n")
	writeTestFile(t, filepath.Join(dir, "d", "x"), "x\n")
	writeTestFile(t, filepath.Join(dir, "d", "y"), "y\n")

	for _, v := range []string{"", "no", "all"} {
		if v != "" {
			runGit(t, dir, "config", "status.showUntrackedFiles", v)
		}
		st, err := repo.HeadState(context.Background())
		if err != nil {
			t.Fatalf("showUntrackedFiles=%q: HeadState: %v", v, err)
		}
		if st.Changes != 3 {
			t.Errorf("showUntrackedFiles=%q: Changes=%d, ожидали 3", v, st.Changes)
		}
		if st.Tracked != 1 {
			t.Errorf("showUntrackedFiles=%q: Tracked=%d, ожидали 1", v, st.Tracked)
		}
	}
}

// Сценарий «переименование в индексе»: git mv f g — одна отслеживаемая запись
// (пара путей считается за одну).
func TestHeadStateStagedRename(t *testing.T) {
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	dir, repo := hsRepo(t)
	runGit(t, dir, "mv", "f", "g")

	st, err := repo.HeadState(context.Background())
	if err != nil {
		t.Fatalf("HeadState: %v", err)
	}
	if st.Changes != 1 {
		t.Errorf("Changes=%d, ожидали 1", st.Changes)
	}
	if st.Tracked != 1 {
		t.Errorf("Tracked=%d, ожидали 1", st.Tracked)
	}
	if st.Branch != "main" {
		t.Errorf("Branch=%q, ожидали %q", st.Branch, "main")
	}
}

// Сценарий «отключённый HEAD»: git checkout --detach — Detached, ветки нет,
// ShortSHA совпадает с rev-parse --short HEAD.
func TestHeadStateDetached(t *testing.T) {
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	dir, repo := hsRepo(t)
	runGit(t, dir, "checkout", "-q", "--detach")
	want := runGit(t, dir, "rev-parse", "--short", "HEAD")

	st, err := repo.HeadState(context.Background())
	if err != nil {
		t.Fatalf("HeadState: %v", err)
	}
	if !st.Detached {
		t.Error("Detached=false, ожидали true")
	}
	if st.Branch != "" {
		t.Errorf("Branch=%q, ожидали пустую строку", st.Branch)
	}
	if st.Unborn {
		t.Error("Unborn=true при отключённом HEAD")
	}
	if st.ShortSHA != want {
		t.Errorf("ShortSHA=%q, ожидали %q", st.ShortSHA, want)
	}
	if st.Changes != 0 || st.Tracked != 0 {
		t.Errorf("Changes=%d Tracked=%d, ожидали 0 и 0", st.Changes, st.Tracked)
	}
}

// Сценарий «репозиторий без коммитов»: Unborn, ветка задана, ошибки нет;
// неотслеживаемый файл даёт Changes 1, Tracked 0.
func TestHeadStateUnborn(t *testing.T) {
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	repo := NewRepo(dir)

	st, err := repo.HeadState(context.Background())
	if err != nil {
		t.Fatalf("HeadState: %v", err)
	}
	if !st.Unborn {
		t.Error("Unborn=false, ожидали true")
	}
	if st.Branch != "main" {
		t.Errorf("Branch=%q, ожидали %q", st.Branch, "main")
	}
	if st.ShortSHA != "" {
		t.Errorf("ShortSHA=%q, ожидали пустую строку", st.ShortSHA)
	}
	if st.Changes != 0 || st.Tracked != 0 {
		t.Errorf("Changes=%d Tracked=%d, ожидали 0 и 0", st.Changes, st.Tracked)
	}

	writeTestFile(t, filepath.Join(dir, "a.txt"), "a\n")
	st, err = repo.HeadState(context.Background())
	if err != nil {
		t.Fatalf("HeadState после создания файла: %v", err)
	}
	if !st.Unborn {
		t.Error("Unborn=false, ожидали true")
	}
	if st.Changes != 1 || st.Tracked != 0 {
		t.Errorf("Changes=%d Tracked=%d, ожидали 1 и 0", st.Changes, st.Tracked)
	}
}

// Сценарий «мусор в .git/HEAD»: HEAD не символьная ссылка и не коммит —
// ошибка *GitError, никогда не Unborn.
func TestHeadStateGarbageHEAD(t *testing.T) {
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	dir, repo := hsRepo(t)
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := repo.HeadState(context.Background())
	if err == nil {
		t.Fatalf("ожидали ошибку, получили состояние %+v", st)
	}
	var ge *GitError
	if !errors.As(err, &ge) {
		t.Fatalf("err=%T %v, ожидали *GitError", err, err)
	}
	if st.Unborn {
		t.Error("Unborn=true при мусоре в HEAD")
	}
}

// Сценарий «ссылка ветки на отсутствующий объект»: refs/heads/main перезаписан
// правильным 40-символьным SHA несуществующего объекта — ошибка *GitError,
// не Unborn.
func TestHeadStateBranchRefMissingObject(t *testing.T) {
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	dir, repo := hsRepo(t)
	sha := strings.Repeat("a", 40)
	if err := os.WriteFile(filepath.Join(dir, ".git", "refs", "heads", "main"), []byte(sha+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := repo.HeadState(context.Background())
	if err == nil {
		t.Fatalf("ожидали ошибку, получили состояние %+v", st)
	}
	var ge *GitError
	if !errors.As(err, &ge) {
		t.Fatalf("err=%T %v, ожидали *GitError", err, err)
	}
	if st.Unborn {
		t.Error("Unborn=true при ссылке на отсутствующий объект")
	}
}

// Сценарий «отключённый HEAD с отсутствующим объектом»: в .git/HEAD записан
// несуществующий 40-символьный SHA — ошибка *GitError.
func TestHeadStateDetachedMissingObject(t *testing.T) {
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	dir, repo := hsRepo(t)
	runGit(t, dir, "checkout", "-q", "--detach")
	sha := strings.Repeat("b", 40)
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte(sha+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := repo.HeadState(context.Background())
	if err == nil {
		t.Fatalf("ожидали ошибку, получили состояние %+v", st)
	}
	var ge *GitError
	if !errors.As(err, &ge) {
		t.Fatalf("err=%T %v, ожидали *GitError", err, err)
	}
	if st.Unborn {
		t.Error("Unborn=true при HEAD с несуществующим объектом")
	}
}

// Сценарий «отменённый контекст»: HeadState возвращает ошибку *GitError.
func TestHeadStateCanceledCtx(t *testing.T) {
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	_, repo := hsRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := repo.HeadState(ctx); err == nil {
		t.Fatal("ожидали ошибку при отменённом контексте")
	} else {
		var ge *GitError
		if !errors.As(err, &ge) {
			t.Fatalf("err=%T %v, ожидали *GitError", err, err)
		}
	}
}

// Сценарии парсинга вывода porcelain -z: префикс из 3 символов, «??» —
// неотслеживаемые, запись R/C с дополнительным путём — одна запись, «!!» — пропуск.
func TestParsePorcelainZ(t *testing.T) {
	cases := []struct {
		in               string
		changes, tracked int
	}{
		{"", 0, 0},
		{" M f\x00", 1, 1},
		{"?? a.txt\x00", 1, 0},
		{"?? d/\x00", 1, 0},
		{" M f\x00?? a.txt\x00?? d/\x00", 3, 1},
		{"R  g\x00f\x00", 1, 1},
		{"C  a\x00b\x00", 1, 1},
		{"R  g\x00f\x00?? a\x00", 2, 1},
		{"A  n\x00 M m\x00D  o\x00", 3, 3},
		{"!! z\x00", 0, 0},
	}
	for _, c := range cases {
		changes, tracked := parsePorcelainZ([]byte(c.in))
		if changes != c.changes || tracked != c.tracked {
			t.Errorf("parsePorcelainZ(%q) = (%d, %d), ожидали (%d, %d)", c.in, changes, tracked, c.changes, c.tracked)
		}
	}
}

// Формат GitError.Error(): «<Op>: <Err>» плюс обрезанный stderr, если он есть;
// Unwrap отдаёт Err; errors.As находит ошибку через цепочку обёрток.
func TestGitError(t *testing.T) {
	base := errors.New("exit status 128")

	e := &GitError{Op: "read HEAD", Stderr: "\nfatal: bad ref\n", Err: base}
	if want := "read HEAD: exit status 128: fatal: bad ref"; e.Error() != want {
		t.Errorf("Error()=%q, ожидали %q", e.Error(), want)
	}
	if e.Unwrap() != base {
		t.Errorf("Unwrap()=%v, ожидали %v", e.Unwrap(), base)
	}

	e2 := &GitError{Op: "read HEAD", Err: base}
	if want := "read HEAD: exit status 128"; e2.Error() != want {
		t.Errorf("Error()=%q, ожидали %q", e2.Error(), want)
	}

	wrapped := fmt.Errorf("inspect HEAD: %w", e)
	var ge *GitError
	if !errors.As(wrapped, &ge) {
		t.Fatalf("errors.As не нашёл *GitError в %v", wrapped)
	}
	if ge != e {
		t.Errorf("errors.As вернул %v, ожидали тот же экземпляр", ge)
	}
}
