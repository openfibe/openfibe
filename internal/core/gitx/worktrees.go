package gitx

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// LocalBranch — локальная ветка: короткое имя и полный SHA коммита.
type LocalBranch struct {
	Name string // short name, e.g. "main", "feature/x"
	SHA  string // full commit id
}

// LocalBranches возвращает локальные ветки репозитория, отсортированные по имени.
func (r *Repo) LocalBranches(ctx context.Context) ([]LocalBranch, error) {
	res, err := r.git(ctx, r.Root, "for-each-ref", "refs/heads", "--format=%(refname)%00%(objectname)\n")
	if err != nil {
		return nil, fmt.Errorf("list local branches: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	var out []LocalBranch
	for _, line := range strings.Split(string(res.Stdout), "\n") {
		if line == "" {
			continue
		}
		ref, sha, ok := strings.Cut(line, "\x00")
		if !ok {
			continue
		}
		out = append(out, LocalBranch{Name: strings.TrimPrefix(ref, "refs/heads/"), SHA: sha})
	}
	slices.SortFunc(out, func(a, b LocalBranch) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// WorktreeEntry — один worktree из вывода git worktree list --porcelain -z.
type WorktreeEntry struct {
	Path           string // absolute path exactly as git reports it
	HEAD           string // full commit id, "" if absent
	Branch         string // short branch name ("refs/heads/" stripped), "" when detached or bare
	Detached       bool
	Bare           bool
	Locked         bool
	LockReason     string
	Prunable       bool
	PrunableReason string
	Main           bool // true only for the first entry
}

// Worktrees перечисляет worktree репозитория (первый — основной). Пути проходят
// через EvalSymlinks, если каталог на диске ещё есть: удалённый каталог остаётся
// как его выдал git.
func (r *Repo) Worktrees(ctx context.Context) ([]WorktreeEntry, error) {
	res, err := r.git(ctx, r.Root, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, fmt.Errorf("list worktrees: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	entries, err := ParseWorktreeList(res.Stdout)
	if err != nil {
		return nil, err
	}
	// Ссылки в пути раскрываем: вызывающий сверяет пути после EvalSymlinks.
	for i := range entries {
		if resolved, eErr := filepath.EvalSymlinks(entries[i].Path); eErr == nil {
			entries[i].Path = resolved
		}
	}
	return entries, nil
}

// ParseWorktreeList разбирает вывод `git worktree list --porcelain -z`: поля
// разделены NUL, пустое поле завершает запись worktree, неизвестные атрибуты
// игнорируются. Пустой ввод — пустой список без ошибки.
func ParseWorktreeList(out []byte) ([]WorktreeEntry, error) {
	s := string(out)
	// Незавершённое последнее поле: вывод не кончается нулевым байтом.
	unterminated := s != "" && !strings.HasSuffix(s, "\x00")
	fields := strings.Split(s, "\x00")
	var entries []WorktreeEntry
	var cur WorktreeEntry
	open := false // идёт ли разбор текущей записи
	for i, field := range fields {
		if field == "" {
			// Пустое поле завершает текущую запись.
			if open {
				entries = append(entries, cur)
				cur = WorktreeEntry{}
				open = false
			}
			continue
		}
		keyword, value, _ := strings.Cut(field, " ")
		if !open && keyword != "worktree" {
			return nil, fmt.Errorf("parse worktree list: attribute %q before worktree field", keyword)
		}
		if keyword == "worktree" {
			// Новая запись: путь — весь текст после первого пробела.
			if open {
				entries = append(entries, cur)
			}
			cur = WorktreeEntry{Path: value}
			open = true
			continue
		}
		switch keyword {
		case "HEAD":
			cur.HEAD = value
		case "branch":
			// Короткое имя только для refs/heads/, остальные префиксы как есть.
			cur.Branch = strings.TrimPrefix(value, "refs/heads/")
		case "detached":
			cur.Detached = true
		case "bare":
			cur.Bare = true
		case "locked":
			cur.Locked = true
			cur.LockReason = value
		case "prunable":
			cur.Prunable = true
			cur.PrunableReason = value
		}
		// Незавершённое последнее поле с значением: запись сбрасывается с
		// полным атрибутом, затем та же запись с голым ключевым словом.
		if unterminated && i == len(fields)-1 && value != "" {
			entries = append(entries, cur)
			bare := cur
			switch keyword {
			case "locked":
				bare.LockReason = ""
			case "prunable":
				bare.PrunableReason = ""
			}
			entries = append(entries, bare)
			cur = WorktreeEntry{}
			open = false
		}
	}
	// Запись без завершающего пустого поля тоже сбрасывается.
	if open {
		entries = append(entries, cur)
	}
	// Первая запись — основная.
	if len(entries) > 0 {
		entries[0].Main = true
	}
	return entries, nil
}

// WorktreeLocation — расположение корневого каталога Repo относительно репозитория.
type WorktreeLocation struct {
	Linked    bool   // current Root is a linked (non-main) worktree
	MainPath  string // absolute path of the main worktree, symlinks resolved
	GitDir    string // `rev-parse --path-format=absolute --git-dir`, symlinks resolved
	CommonDir string // `rev-parse --path-format=absolute --git-common-dir`, symlinks resolved
}

// Location определяет, является ли Root связанным worktree, и находит основной.
func (r *Repo) Location(ctx context.Context) (WorktreeLocation, error) {
	gitDir, err := r.revParsePath(ctx, "--git-dir")
	if err != nil {
		return WorktreeLocation{}, fmt.Errorf("resolve git dir: %w", err)
	}
	commonDir, err := r.revParsePath(ctx, "--git-common-dir")
	if err != nil {
		return WorktreeLocation{}, fmt.Errorf("resolve git common dir: %w", err)
	}
	entries, err := r.Worktrees(ctx)
	if err != nil {
		return WorktreeLocation{}, err
	}
	if len(entries) == 0 {
		return WorktreeLocation{}, fmt.Errorf("list worktrees: no worktree entries reported by git")
	}
	mainPath, err := filepath.EvalSymlinks(entries[0].Path)
	if err != nil {
		return WorktreeLocation{}, fmt.Errorf("resolve main worktree path: %w", err)
	}
	return WorktreeLocation{
		Linked:    gitDir != commonDir,
		MainPath:  mainPath,
		GitDir:    gitDir,
		CommonDir: commonDir,
	}, nil
}

// revParsePath выполняет git rev-parse --path-format=absolute для флага и
// раскрывает ссылки: отрезается ровно один завершающий перевод строки (в пути
// бывают пробелы), затем EvalSymlinks.
func (r *Repo) revParsePath(ctx context.Context, flag string) (string, error) {
	res, err := r.git(ctx, r.Root, "rev-parse", "--path-format=absolute", flag)
	if err != nil {
		return "", fmt.Errorf("git rev-parse %s: %w (%s)", flag, err, strings.TrimSpace(string(res.Stderr)))
	}
	p := strings.TrimSuffix(string(res.Stdout), "\n")
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	return resolved, nil
}
