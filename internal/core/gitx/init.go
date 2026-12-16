package gitx

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CanInit сообщает, что каталог dir лежит вне git и в нём можно создать репозиторий.
// Каталог, который git отверг по другой причине, — false без ошибки.
func CanInit(ctx context.Context, dir string) (bool, error) {
	if _, err := os.Stat(dir); err != nil {
		return false, fmt.Errorf("check directory: %w", err)
	}
	// Запись .git в dir или выше — репозиторий есть, даже если git его не видит:
	// повреждённый каталог .git он молча пропускает и ищет дальше.
	top, err := filepath.Abs(dir)
	if err != nil {
		return false, fmt.Errorf("check directory: %w", err)
	}
	for {
		if _, err := os.Lstat(filepath.Join(top, ".git")); err == nil {
			return false, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("check directory: %w", err)
		}
		up := filepath.Dir(top)
		if up == top {
			break
		}
		top = up
	}
	// «Голый» репозиторий — тоже репозиторий: ownConfig запретил бы его видеть.
	res, err := Run(ctx, dir, ownEnv(), nil, "-c", "safe.bareRepository=all", "rev-parse", "--git-dir")
	if err == nil {
		return false, nil
	}
	if res.ExitCode <= 0 || ctx.Err() != nil {
		return false, fmt.Errorf("git rev-parse: %w", err)
	}
	return strings.HasPrefix(string(res.Stderr), outsideGit), nil
}

// Init создаёт в dir репозиторий с одним пустым коммитом: рою нужен HEAD. Файлы
// каталога остаются неотслеживаемыми. Каталог, где CanInit — false, — ошибка.
func Init(ctx context.Context, dir string) error {
	ok, err := CanInit(ctx, dir)
	if err != nil {
		return fmt.Errorf("create repository: %w", err)
	}
	if !ok {
		return fmt.Errorf("create repository: git already finds a repository in %s or cannot read it", dir)
	}
	git := func(args ...string) (string, error) {
		res, err := Run(ctx, dir, ownEnv(), nil, args...)
		if err != nil {
			return "", fmt.Errorf("create repository in %s: %w (%s)", dir, err, strings.TrimSpace(string(res.Stderr)))
		}
		return strings.TrimSpace(string(res.Stdout)), nil
	}
	if _, err := git("init", "-q"); err != nil {
		return err
	}
	var commit []string
	for _, key := range []string{"user.name", "user.email"} {
		// Код 1 — настройки нет; остальные сбои покажет сам коммит.
		if v, err := git("config", "--get", key); err != nil || v == "" {
			commit = []string{"-c", "user.name=openfibe", "-c", "user.email=openfibe@local"}
		}
	}
	_, err = git(append(commit, "commit", "-q", "--allow-empty", "-m", "Initial commit")...)
	return err
}
