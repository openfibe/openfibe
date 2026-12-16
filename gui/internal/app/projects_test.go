package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func prjStore(t *testing.T) *history.Store {
	t.Helper()
	st, err := history.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func prjList(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		names = append(names, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// Каталог вне git: отказ с причиной, в каталоге ничего не появилось, в недавних его нет.
func TestOpenProjectOutsideGit(t *testing.T) {
	p := NewProjects(prjStore(t))
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	before := prjList(t, dir)
	_, err := p.Open(context.Background(), dir)
	if err == nil || !strings.Contains(err.Error(), "not a git repository") || !strings.Contains(err.Error(), dir) {
		t.Fatalf("Open = %v", err)
	}
	if after := prjList(t, dir); !slices.Equal(before, after) {
		t.Fatalf("files appeared: %v", after)
	}
	if r, _ := p.Recent(context.Background()); len(r) != 0 {
		t.Fatalf("recent = %v", r)
	}
}

// Недавние: последний открытый первым, без повторов, не больше десяти, путь —
// ключ репозитория (без ссылок), как у fibe.
func TestProjectsRecent(t *testing.T) {
	ctx := context.Background()
	st := prjStore(t)
	p := NewProjects(st)
	var repos []string
	for i := 0; i < 12; i++ {
		repos = append(repos, relGitRepo(t))
	}
	for _, r := range repos {
		if _, err := p.Open(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repos[3], link); err != nil {
		t.Fatal(err)
	}
	x, err := p.Open(ctx, link)
	if err != nil {
		t.Fatal(err)
	}
	if x.Root != repos[3] || x.Name != filepath.Base(repos[3]) {
		t.Fatalf("project = %+v", x)
	}
	got, err := NewProjects(st).Recent(ctx) // другой экземпляр — после перезапуска
	if err != nil {
		t.Fatal(err)
	}
	want := []string{repos[3], repos[11], repos[10], repos[9], repos[8], repos[7], repos[6], repos[5], repos[4], repos[2]}
	var roots []string
	for _, r := range got {
		roots = append(roots, r.Root)
	}
	if !slices.Equal(roots, want) {
		t.Fatalf("recent = %v\nwant %v", roots, want)
	}
}

// Подкаталог репозитория открывается как проект (решение 27).
func TestOpenProjectSubdirectory(t *testing.T) {
	repo := relGitRepo(t)
	sub := filepath.Join(repo, "web")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	x, err := NewProjects(prjStore(t)).Open(context.Background(), sub)
	if err != nil || x.Root != sub {
		t.Fatalf("Open = %+v, %v", x, err)
	}
}

// Уборка снимков идёт в фоне при запуске и заканчивается без ошибки.
func TestOpenRunsCleanup(t *testing.T) {
	core := relOpen(t, "http://127.0.0.1:1")
	select {
	case <-core.CleanupDone():
	case <-time.After(10 * time.Second):
		t.Fatal("cleanup did not finish")
	}
	if err := core.CleanupErr(); err != nil {
		t.Fatal(err)
	}
}

// «Согласие»: каталог вне git после создания репозитория открыт и стоит первым в недавних.
func TestCreateRepository(t *testing.T) {
	ctx := context.Background()
	p := NewProjects(prjStore(t))
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	if ok, err := p.CanCreate(ctx, dir); !ok || err != nil {
		t.Fatalf("CanCreate = %v, %v", ok, err)
	}
	x, err := p.Create(ctx, dir)
	if err != nil || x.Root != dir {
		t.Fatalf("Create = %+v, %v", x, err)
	}
	if r, _ := p.Recent(ctx); len(r) != 1 || r[0].Root != dir {
		t.Fatalf("recent = %v", r)
	}
	if ok, err := p.CanCreate(ctx, dir); ok || err != nil {
		t.Fatalf("CanCreate of a repository = %v, %v", ok, err)
	}
}

// «Репозиторий появился, пока вопрос открыт»: ошибка, второго коммита нет, проект не открыт.
func TestCreateRepositoryInsideGit(t *testing.T) {
	ctx := context.Background()
	p := NewProjects(prjStore(t))
	dir := relGitRepo(t)
	before := prjList(t, dir)
	if _, err := p.Create(ctx, dir); err == nil {
		t.Fatal("Create in a repository succeeded")
	}
	if after := prjList(t, dir); !slices.Equal(before, after) {
		t.Fatalf("files appeared: %v", after)
	}
	if r, _ := p.Recent(ctx); len(r) != 0 {
		t.Fatalf("recent = %v", r)
	}
}
