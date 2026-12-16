package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// MaxFirstFile — файлы больше в первый коммит сами не попадают.
const MaxFirstFile = 10 << 20

// Причины, по которым путь не входит в первый коммит.
const (
	LeftSecret       = "secret"
	LeftDependencies = "dependencies"
	LeftLarge        = "large"
	LeftRepository   = "repository"
)

// ErrHasCommits — в проекте уже есть коммит: создавать нечего.
var ErrHasCommits = errors.New("the project already has commits")

// Left — путь, который в первый коммит не войдёт, и почему; каталог — с «/» на конце.
type Left struct{ Path, Reason string }

// FirstCommit — что войдёт в первый коммит каталога.
type FirstCommit struct {
	State State // StateOutside или StateEmpty
	Files []string
	Left  []Left
	// fresh — файлы из Files, которых ещё нет в индексе.
	fresh []string
}

// PlanFirstCommit перечисляет файлы первого коммита dir, ничего в нём не создавая.
// secret узнаёт файлы секретов. Уже проиндексированное пользователем входит всегда.
func PlanFirstCommit(ctx context.Context, dir string, secret func(string) bool) (FirstCommit, error) {
	st, err := StateOf(ctx, dir)
	if err != nil {
		return FirstCommit{}, fmt.Errorf("plan the first commit: %w", err)
	}
	fc := FirstCommit{State: st}
	env := ownEnv()
	switch st {
	case StateMissing:
		return FirstCommit{}, fmt.Errorf("plan the first commit: %w", ErrNotInstalled)
	case StateReady:
		return FirstCommit{}, fmt.Errorf("plan the first commit: %w", ErrHasCommits)
	case StateOutside:
		// Список даёт git: так действуют .gitignore папки и общие правила пользователя.
		tmp, err := os.MkdirTemp("", "fibe-first-")
		if err != nil {
			return FirstCommit{}, fmt.Errorf("plan the first commit: %w", err)
		}
		defer os.RemoveAll(tmp)
		if _, err := firstGit(ctx, tmp, env, nil, "init", "-q", "--bare", "--template=", "."); err != nil {
			return FirstCommit{}, err
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return FirstCommit{}, fmt.Errorf("plan the first commit: %w", err)
		}
		env = append(env, "GIT_DIR="+tmp, "GIT_WORK_TREE="+abs)
	case StateEmpty:
		out, err := firstGit(ctx, dir, env, nil, "ls-files", "-z", "--cached", "--", ":/")
		if err != nil {
			return FirstCommit{}, err
		}
		fc.Files = splitNul(out)
	}
	out, err := firstGit(ctx, dir, env, nil, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return FirstCommit{}, err
	}
	left := map[string]string{}
	for _, p := range splitNul(out) {
		if p == ".fibe" || strings.HasPrefix(p, ".fibe/") {
			continue
		}
		path, reason := leftOut(dir, p, secret)
		if reason != "" {
			left[path] = reason
			continue
		}
		fc.fresh = append(fc.fresh, p)
	}
	for p, r := range left {
		fc.Left = append(fc.Left, Left{Path: p, Reason: r})
	}
	slices.SortFunc(fc.Left, func(a, b Left) int { return strings.Compare(a.Path, b.Path) })
	fc.Files = append(fc.Files, fc.fresh...)
	slices.Sort(fc.Files)
	return fc, nil
}

// leftOut — почему p не входит; каталог зависимостей назван целиком, а не по файлам.
func leftOut(dir, p string, secret func(string) bool) (path, reason string) {
	if strings.HasSuffix(p, "/") {
		return p, LeftRepository // вложенный репозиторий git называет каталогом
	}
	parts := strings.Split(p, "/")
	for i, name := range parts[:len(parts)-1] {
		if IsNoiseDir(name) {
			return strings.Join(parts[:i+1], "/") + "/", LeftDependencies
		}
	}
	if secret(p) {
		return p, LeftSecret
	}
	if info, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(p))); err == nil && info.Mode().IsRegular() && info.Size() > MaxFirstFile {
		return p, LeftLarge
	}
	return p, ""
}

// CreateFirstCommit создаёт в dir репозиторий, если его нет, и первый коммит из файлов
// files — показанных пользователю. Список сверяется заново: появившееся после показа не
// входит, пропавшее и ставшее исключением пропускается. Добавленное после показа в индекс
// самим пользователем — ошибка: список надо показать заново.
func CreateFirstCommit(ctx context.Context, dir string, files []string, secret func(string) bool) error {
	fc, err := PlanFirstCommit(ctx, dir, secret)
	if err != nil {
		return err
	}
	shown := make(map[string]bool, len(files))
	for _, p := range files {
		shown[p] = true
	}
	// Коммит берёт индекс целиком: непоказанное в нём молча не коммитится.
	for _, p := range fc.Files {
		if !shown[p] && !slices.Contains(fc.fresh, p) {
			return fmt.Errorf("the list of files changed after it was shown: %s is staged now; check the list again", p)
		}
	}
	env := ownEnv()
	if fc.State == StateOutside {
		if _, err := firstGit(ctx, dir, env, nil, "init", "-q"); err != nil {
			return err
		}
	}
	var spec bytes.Buffer
	for _, p := range fc.fresh {
		if shown[p] {
			spec.WriteString(p + "\x00")
		}
	}
	if spec.Len() > 0 {
		if _, err := firstGit(ctx, dir, env, spec.Bytes(), "--literal-pathspecs", "add", "--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return err
		}
	}
	var commit []string
	for _, key := range []string{"user.name", "user.email"} {
		// Код 1 — настройки нет; остальные сбои покажет сам коммит.
		if v, err := firstGit(ctx, dir, env, nil, "config", "--get", key); err != nil || strings.TrimSpace(string(v)) == "" {
			commit = []string{"-c", "user.name=openfibe", "-c", "user.email=openfibe@local"}
		}
	}
	_, err = firstGit(ctx, dir, env, nil, append(commit, "commit", "-q", "--allow-empty", "-m", "Initial commit")...)
	return err
}

func firstGit(ctx context.Context, dir string, env []string, stdin []byte, args ...string) ([]byte, error) {
	res, err := Run(ctx, dir, env, stdin, args...)
	if err != nil {
		return nil, fmt.Errorf("create the first commit in %s: %w (%s)", dir, err, strings.TrimSpace(string(res.Stderr)))
	}
	return res.Stdout, nil
}

func splitNul(b []byte) []string {
	var out []string
	for p := range strings.SplitSeq(string(b), "\x00") {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
