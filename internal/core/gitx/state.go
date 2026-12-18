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

// State — что у каталога проекта с git.
type State string

const (
	StateMissing State = "missing" // программы git нет
	StateOutside State = "outside" // каталог вне репозитория
	StateEmpty   State = "empty"   // репозиторий без коммитов
	StateReady   State = "ready"   // есть HEAD
)

// RejectedError — git не принимает каталог: чужой владелец, повреждённый .git, «голый»
// репозиторий. Создавать в нём репозиторий нельзя.
type RejectedError struct{ Dir, Reason string }

func (e *RejectedError) Error() string { return e.Dir + ": " + e.Reason }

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

// WorktreeEnv исключает перенаправление команд чата в чужую копию через окружение.
func WorktreeEnv() []string { return ownEnv() }

// ownEnv — окружение процесса без repoVars; ответы git не переведены.
func ownEnv() []string {
	var out []string
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); !repoVars[name] && name != "LC_ALL" {
			out = append(out, e)
		}
	}
	return append(out, "LC_ALL=C")
}

// StateOf определяет состояние каталога dir; каталог, который git отверг, — *RejectedError.
func StateOf(ctx context.Context, dir string) (State, error) {
	if info, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("check directory: %w", err)
	} else if !info.IsDir() {
		return "", fmt.Errorf("check directory: %s is not a directory", dir)
	}
	if Installed() != nil {
		return StateMissing, nil
	}
	res, err := Run(ctx, dir, ownEnv(), nil, "rev-parse", "--is-inside-work-tree")
	if err == nil {
		if strings.TrimSpace(string(res.Stdout)) != "true" {
			return "", &RejectedError{Dir: dir, Reason: "the folder is inside a .git directory or a bare repository"}
		}
		return headState(ctx, dir)
	}
	if res.ExitCode <= 0 || ctx.Err() != nil {
		return "", fmt.Errorf("git rev-parse: %w", err)
	}
	if !strings.HasPrefix(string(res.Stderr), outsideGit) {
		line, _, _ := strings.Cut(strings.TrimSpace(string(res.Stderr)), "\n")
		return "", &RejectedError{Dir: dir, Reason: strings.TrimPrefix(line, "fatal: ")}
	}
	// Повреждённый каталог .git git молча пропускает и ищет выше: запись .git в dir или
	// выше — репозиторий есть, вложенный в него не создаётся.
	found, err := dotGit(dir)
	if err != nil {
		return "", err
	}
	if found != "" {
		return "", &RejectedError{Dir: dir, Reason: "git cannot read the repository at " + found}
	}
	return StateOutside, nil
}

func headState(ctx context.Context, dir string) (State, error) {
	res, err := Run(ctx, dir, ownEnv(), nil, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	switch {
	case err == nil:
		return StateReady, nil
	case res.ExitCode == 1 && ctx.Err() == nil:
		return StateEmpty, nil
	case res.ExitCode <= 0 || ctx.Err() != nil:
		return "", fmt.Errorf("git rev-parse: %w", err)
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(res.Stderr)), "\n")
	return "", &RejectedError{Dir: dir, Reason: strings.TrimPrefix(line, "fatal: ")}
}

// dotGit — ближайшая запись .git в dir или выше; "" — нет.
func dotGit(dir string) (string, error) {
	top, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("check directory: %w", err)
	}
	for {
		p := filepath.Join(top, ".git")
		if _, err := os.Lstat(p); err == nil {
			return p, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("check directory: %w", err)
		}
		up := filepath.Dir(top)
		if up == top {
			return "", nil
		}
		top = up
	}
}
