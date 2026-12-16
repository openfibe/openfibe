package app

import (
	"context"
	"os"
	"os/exec"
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

// desktop-app «Каталог не в git» и «Проект без программы git»: папка открывается, в ней
// ничего не появилось, она первая в недавних.
func TestOpenProjectOutsideGit(t *testing.T) {
	for _, installed := range []bool{true, false} {
		p := NewProjects(prjStore(t))
		dir, _ := filepath.EvalSymlinks(t.TempDir())
		if !installed {
			t.Setenv("PATH", t.TempDir())
		}
		x, err := p.Open(context.Background(), dir)
		if err != nil || x.Root != dir {
			t.Fatalf("git installed %v: Open = %+v, %v", installed, x, err)
		}
		if after := prjList(t, dir); len(after) != 1 {
			t.Fatalf("files appeared: %v", after)
		}
		if r, _ := p.Recent(context.Background()); len(r) != 1 || r[0].Root != dir {
			t.Fatalf("recent = %v", r)
		}
	}
}

// Файл вместо каталога — отказ.
func TestOpenProjectFile(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewProjects(prjStore(t)).Open(context.Background(), f); err == nil {
		t.Fatal("a file opened as a project")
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

// «Каталог, который git отверг»: в отказе причина git, а не «не репозиторий», и проект не открыт.
func TestOpenProjectRejectedByGit(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct{ bare, foreign bool }{
		"bare":          {bare: true},
		"another owner": {foreign: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := NewProjects(prjStore(t))
			dir, want := relGitRepo(t), "dubious ownership"
			if c.bare {
				want = "bare repository"
				dir, _ = filepath.EvalSymlinks(t.TempDir())
				if out, err := exec.Command("git", "-C", dir, "init", "-q", "--bare").CombinedOutput(); err != nil {
					t.Fatalf("git init: %v: %s", err, out)
				}
			}
			if c.foreign {
				t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
			}
			_, err := p.Open(ctx, dir)
			if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), dir) ||
				strings.Contains(err.Error(), "not a git repository") || strings.Contains(err.Error(), "\n") {
				t.Fatalf("Open = %v", err)
			}
		})
	}
}
