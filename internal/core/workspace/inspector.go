package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Inspector — необязательная зависимость обзора: базовая ветка репозитория,
// проверка слияния и регистрация рабочей копии в общем git-каталоге.
type Inspector interface {
	DetectBase(ctx context.Context, dir string) (gitx.BaseBranch, bool, error)
	IsMerged(ctx context.Context, dir, head, baseRef string) (bool, error)
	// Registration ищет регистрацию копии wtPath в общем git-каталоге
	// репозитория, содержащего dir: читает <common>/worktrees/*/gitdir
	// (содержимое без хвостового "/.git", сравнение после нормализации),
	// НЕ запуская git внутри wtPath; at — время изменения commondir этой
	// регистрации; совпадения нет — ok=false без ошибки.
	Registration(ctx context.Context, dir, wtPath string) (id string, at time.Time, ok bool, err error)
}

// inspectorImpl — реализация Inspector поверх gitx; locks может быть nil.
type inspectorImpl struct {
	locks *gitx.WorktreeLocks
}

// NewInspector создаёт Inspector с общим реестром мьютексов worktree.
func NewInspector(locks *gitx.WorktreeLocks) Inspector {
	return &inspectorImpl{locks: locks}
}

func (i *inspectorImpl) DetectBase(ctx context.Context, dir string) (gitx.BaseBranch, bool, error) {
	return gitx.NewRepoShared(dir, i.locks).DetectBase(ctx)
}

func (i *inspectorImpl) IsMerged(ctx context.Context, dir, head, baseRef string) (bool, error) {
	return gitx.NewRepoShared(dir, i.locks).IsMerged(ctx, head, baseRef)
}

// Registration: общий git-каталог узнаём только из dir (git внутри wtPath не
// запускаем), каталог регистрации читаем с диска; путь копии и содержимое
// gitdir сравниваем после нормализации.
func (i *inspectorImpl) Registration(ctx context.Context, dir, wtPath string) (string, time.Time, bool, error) {
	res, err := gitx.Run(ctx, dir, nil, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", time.Time{}, false, err
	}
	common := strings.TrimSpace(string(res.Stdout))
	if common == "" {
		return "", time.Time{}, false, nil
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	root := filepath.Join(common, "worktrees")
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			// Регистраций нет — совпадения тоже нет.
			return "", time.Time{}, false, nil
		}
		return "", time.Time{}, false, err
	}
	want := normalize(wtPath)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		data, rErr := os.ReadFile(filepath.Join(root, e.Name(), "gitdir"))
		if rErr != nil {
			continue
		}
		gd := strings.TrimSuffix(string(data), "\n")
		gd = strings.TrimSuffix(gd, "/.git")
		if normalize(gd) != want {
			continue
		}
		st, sErr := os.Stat(filepath.Join(root, e.Name(), "commondir"))
		if sErr != nil {
			continue
		}
		return e.Name(), st.ModTime(), true, nil
	}
	return "", time.Time{}, false, nil
}
