package gitx

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// mgRepo — новый репозиторий в t.TempDir() с начальной веткой branch и одним
// коммитом с отслеживаемым файлом f; окружение герметично (глобальный и
// системный конфиг отключены), user.name/email заданы в конфиге репозитория.
// Если git не установлен — тест пропускается.
func mgRepo(t *testing.T, branch string) (string, *Repo) {
	t.Helper()
	if Installed() != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", branch)
	runGit(t, dir, "config", "user.name", "test")
	runGit(t, dir, "config", "user.email", "test@local")
	writeTestFile(t, filepath.Join(dir, "f"), "content\n")
	runGit(t, dir, "add", "f")
	runGit(t, dir, "commit", "-qm", "initial")
	return dir, NewRepo(dir)
}

// mgCommit — новый отслеживаемый файл name с телом body, индекс и коммит.
func mgCommit(t *testing.T, dir, name, body string) {
	t.Helper()
	writeTestFile(t, filepath.Join(dir, name), body)
	runGit(t, dir, "add", name)
	runGit(t, dir, "commit", "-qm", "add "+name)
}

// Сценарий «только main»: DetectBase находит локальную ветку main.
func TestMergedDetectBaseMain(t *testing.T) {
	_, repo := mgRepo(t, "main")
	base, ok, err := repo.DetectBase(context.Background())
	if err != nil {
		t.Fatalf("DetectBase: %v", err)
	}
	if !ok {
		t.Fatal("DetectBase: ok=false, ожидали true")
	}
	want := BaseBranch{Ref: "refs/heads/main", Name: "main", Short: "main"}
	if base != want {
		t.Errorf("DetectBase = %+v, ожидали %+v", base, want)
	}
}

// Сценарий «только master»: main нет, база — локальная ветка master.
func TestMergedDetectBaseMaster(t *testing.T) {
	_, repo := mgRepo(t, "master")
	base, ok, err := repo.DetectBase(context.Background())
	if err != nil {
		t.Fatalf("DetectBase: %v", err)
	}
	if !ok {
		t.Fatal("DetectBase: ok=false, ожидали true")
	}
	want := BaseBranch{Ref: "refs/heads/master", Name: "master", Short: "master"}
	if base != want {
		t.Errorf("DetectBase = %+v, ожидали %+v", base, want)
	}
}

// Сценарий «нет базы»: только ветка trunk — ok=false, err=nil.
func TestMergedDetectBaseNone(t *testing.T) {
	_, repo := mgRepo(t, "trunk")
	base, ok, err := repo.DetectBase(context.Background())
	if err != nil {
		t.Fatalf("DetectBase: %v", err)
	}
	if ok {
		t.Errorf("DetectBase: ok=true с %+v, ожидали ok=false", base)
	}
}

// Сценарий «origin/HEAD задан»: refs/remotes/origin/dev через update-ref и
// symbolic-ref, локальная ветка main тоже есть — приоритет у origin/HEAD.
func TestMergedDetectBaseOriginHead(t *testing.T) {
	dir, repo := mgRepo(t, "main")
	runGit(t, dir, "update-ref", "refs/remotes/origin/dev", "HEAD")
	runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/dev")

	base, ok, err := repo.DetectBase(context.Background())
	if err != nil {
		t.Fatalf("DetectBase: %v", err)
	}
	if !ok {
		t.Fatal("DetectBase: ok=false, ожидали true")
	}
	want := BaseBranch{Ref: "refs/remotes/origin/dev", Name: "origin/dev", Short: "dev"}
	if base != want {
		t.Errorf("DetectBase = %+v, ожидали %+v", base, want)
	}
}

// Сценарий «висячий origin/HEAD»: symbolic-ref на отсутствующий ref —
// проверка коммита не проходит, DetectBase откатывается к локальной main.
func TestMergedDetectBaseDanglingOriginHead(t *testing.T) {
	dir, repo := mgRepo(t, "main")
	runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/gone")

	base, ok, err := repo.DetectBase(context.Background())
	if err != nil {
		t.Fatalf("DetectBase: %v", err)
	}
	if !ok {
		t.Fatal("DetectBase: ok=false, ожидали true")
	}
	want := BaseBranch{Ref: "refs/heads/main", Name: "main", Short: "main"}
	if base != want {
		t.Errorf("DetectBase = %+v, ожидали %+v", base, want)
	}
}

// Сценарий «origin/HEAD не на origin/»: символьная ссылка на refs/heads/main
// игнорируется, DetectBase находит локальную main.
func TestMergedDetectBaseOriginHeadNotOrigin(t *testing.T) {
	dir, repo := mgRepo(t, "main")
	runGit(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/heads/main")

	base, ok, err := repo.DetectBase(context.Background())
	if err != nil {
		t.Fatalf("DetectBase: %v", err)
	}
	if !ok {
		t.Fatal("DetectBase: ok=false, ожидали true")
	}
	want := BaseBranch{Ref: "refs/heads/main", Name: "main", Short: "main"}
	if base != want {
		t.Errorf("DetectBase = %+v, ожидали %+v", base, want)
	}
}

// Сценарий «ветка f»: без своих коммитов f слита с main (true, 0); после двух
// своих коммитов — не слита (false, 2); после fast-forward merge — снова
// слита (true, 0).
func TestMergedIsMergedCountUnmerged(t *testing.T) {
	dir, repo := mgRepo(t, "main")
	ctx := context.Background()

	runGit(t, dir, "checkout", "-q", "-b", "f")
	merged, err := repo.IsMerged(ctx, "refs/heads/f", "refs/heads/main")
	if err != nil {
		t.Fatalf("IsMerged без коммитов: %v", err)
	}
	if !merged {
		t.Error("IsMerged без своих коммитов = false, ожидали true")
	}
	n, err := repo.CountUnmerged(ctx, "refs/heads/f", "refs/heads/main")
	if err != nil {
		t.Fatalf("CountUnmerged без коммитов: %v", err)
	}
	if n != 0 {
		t.Errorf("CountUnmerged без своих коммитов = %d, ожидали 0", n)
	}

	mgCommit(t, dir, "a1", "1\n")
	mgCommit(t, dir, "a2", "2\n")
	merged, err = repo.IsMerged(ctx, "refs/heads/f", "refs/heads/main")
	if err != nil {
		t.Fatalf("IsMerged с коммитами: %v", err)
	}
	if merged {
		t.Error("IsMerged с двумя коммитами = true, ожидали false")
	}
	n, err = repo.CountUnmerged(ctx, "refs/heads/f", "refs/heads/main")
	if err != nil {
		t.Fatalf("CountUnmerged с коммитами: %v", err)
	}
	if n != 2 {
		t.Errorf("CountUnmerged с двумя коммитами = %d, ожидали 2", n)
	}

	runGit(t, dir, "checkout", "-q", "main")
	runGit(t, dir, "merge", "--ff-only", "f")
	merged, err = repo.IsMerged(ctx, "refs/heads/f", "refs/heads/main")
	if err != nil {
		t.Fatalf("IsMerged после merge: %v", err)
	}
	if !merged {
		t.Error("IsMerged после fast-forward merge = false, ожидали true")
	}
	n, err = repo.CountUnmerged(ctx, "refs/heads/f", "refs/heads/main")
	if err != nil {
		t.Fatalf("CountUnmerged после merge: %v", err)
	}
	if n != 0 {
		t.Errorf("CountUnmerged после fast-forward merge = %d, ожидали 0", n)
	}
}

// Сценарий «отключённый HEAD на свежем коммите»: коммит не принадлежит ни
// одной ветке — CountUnreachable 1 и без baseRef, и с refs/heads/main.
func TestMergedCountUnreachableDetachedCommit(t *testing.T) {
	dir, repo := mgRepo(t, "main")
	runGit(t, dir, "checkout", "-q", "--detach")
	mgCommit(t, dir, "x", "x\n")
	oid := runGit(t, dir, "rev-parse", "HEAD")

	for _, baseRef := range []string{"", "refs/heads/main"} {
		n, err := repo.CountUnreachable(context.Background(), oid, baseRef)
		if err != nil {
			t.Fatalf("CountUnreachable(%q): %v", baseRef, err)
		}
		if n != 1 {
			t.Errorf("CountUnreachable(%q) = %d, ожидали 1", baseRef, n)
		}
	}
}

// Сценарий «отключённый HEAD на кончике ветки g»: коммит достижим из ветки g,
// поэтому недостижимых коммитов нет при обоих значениях baseRef.
func TestMergedCountUnreachableBranchTip(t *testing.T) {
	dir, repo := mgRepo(t, "main")
	runGit(t, dir, "checkout", "-q", "-b", "g")
	mgCommit(t, dir, "y", "y\n")
	oid := runGit(t, dir, "rev-parse", "HEAD")
	runGit(t, dir, "checkout", "-q", "--detach")

	for _, baseRef := range []string{"", "refs/heads/main"} {
		n, err := repo.CountUnreachable(context.Background(), oid, baseRef)
		if err != nil {
			t.Fatalf("CountUnreachable(%q): %v", baseRef, err)
		}
		if n != 0 {
			t.Errorf("CountUnreachable(%q) = %d, ожидали 0", baseRef, n)
		}
	}
}

// Сценарий «нет базы, только trunk»: отключённый HEAD с коммитом от trunk —
// один недостижимый коммит при пустом baseRef.
func TestMergedCountUnreachableTrunkOnly(t *testing.T) {
	dir, repo := mgRepo(t, "trunk")
	runGit(t, dir, "checkout", "-q", "--detach")
	mgCommit(t, dir, "z", "z\n")
	oid := runGit(t, dir, "rev-parse", "HEAD")

	n, err := repo.CountUnreachable(context.Background(), oid, "")
	if err != nil {
		t.Fatalf("CountUnreachable: %v", err)
	}
	if n != 1 {
		t.Errorf("CountUnreachable = %d, ожидали 1", n)
	}
}

// Сценарий «несуществующая база»: IsMerged с refs/heads/nope — ошибка
// *GitError (git завершается с кодом 128, это не «не слита»).
func TestMergedIsMergedMissingBase(t *testing.T) {
	_, repo := mgRepo(t, "main")
	if _, err := repo.IsMerged(context.Background(), "HEAD", "refs/heads/nope"); err == nil {
		t.Fatal("IsMerged с refs/heads/nope: ожидали ошибку")
	} else {
		var ge *GitError
		if !errors.As(err, &ge) {
			t.Fatalf("err=%T %v, ожидали *GitError", err, err)
		}
	}
}
