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

// outsideGit — начало ответа git для каталога, у которого нет репозитория ни в нём,
// ни выше. С тем же кодом 128 git отвечает на чужого владельца и повреждённый .git.
const outsideGit = "fatal: not a git repository (or any "

// repoVars — переменные, задающие git другой репозиторий (git rev-parse
// --local-env-vars без настроек): с GIT_DIR git init создал бы его не в dir.
var repoVars = map[string]bool{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true, "GIT_OBJECT_DIRECTORY": true, "GIT_DIR": true,
	"GIT_WORK_TREE": true, "GIT_IMPLICIT_WORK_TREE": true, "GIT_GRAFT_FILE": true,
	"GIT_INDEX_FILE": true, "GIT_NO_REPLACE_OBJECTS": true, "GIT_REPLACE_REF_BASE": true,
	"GIT_PREFIX": true, "GIT_SHALLOW_FILE": true, "GIT_COMMON_DIR": true, "GIT_NAMESPACE": true,
}

// initEnv — окружение процесса без repoVars; ответы git не переведены.
func initEnv() []string {
	var out []string
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); !repoVars[name] && name != "LC_ALL" {
			out = append(out, e)
		}
	}
	return append(out, "LC_ALL=C")
}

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
	res, err := Run(ctx, dir, initEnv(), nil, "-c", "safe.bareRepository=all", "rev-parse", "--git-dir")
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
		res, err := Run(ctx, dir, initEnv(), nil, args...)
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
