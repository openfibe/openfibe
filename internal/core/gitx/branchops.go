package gitx

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Сентинелы операций с ветками: их видит вызывающий через errors.Is.
var (
	ErrInvalidBranchName = errors.New("invalid branch name")
	ErrBranchExists      = errors.New("branch already exists")
	ErrBranchMissing     = errors.New("local branch does not exist")
)

// CheckBranchName проверяет имя ветки: сначала чистые проверки Go без запуска
// git (пустое имя, ведущий дефис, HEAD, @ и подстрока «@{»), затем
// git check-ref-format. Некорректное имя — ошибка с ErrInvalidBranchName;
// сбой git (отмена контекста, запуск) — *GitError.
func (r *Repo) CheckBranchName(ctx context.Context, name string) error {
	switch {
	case name == "", strings.HasPrefix(name, "-"), name == "HEAD", name == "@", strings.Contains(name, "@{"):
		return fmt.Errorf("%w: %q", ErrInvalidBranchName, name)
	}
	res, err := r.hsGit(ctx, "check-ref-format", "refs/heads/"+name)
	if err != nil {
		// Корректное имя при живом контексте git отклоняет кодом выхода: это
		// ErrInvalidBranchName; прочее (отмена, сбой запуска) — *GitError.
		if res.ExitCode > 0 && ctx.Err() == nil {
			return fmt.Errorf("%w: %q", ErrInvalidBranchName, name)
		}
		return hsErr("check branch name", res, err)
	}
	return nil
}

// branchExists проверяет наличие локальной ветки: show-ref --verify -q, код
// выхода 1 при живом контексте означает «ветки нет», любой другой отказ —
// *GitError (Op «check branch», не «read HEAD»).
func (r *Repo) branchExists(ctx context.Context, name string) (bool, error) {
	res, err := r.hsGit(ctx, "show-ref", "--verify", "-q", "refs/heads/"+name)
	switch {
	case err == nil:
		return true, nil
	case res.ExitCode == 1 && ctx.Err() == nil:
		return false, nil
	}
	return false, hsErr("check branch", res, err)
}

// SwitchBranch переключается на локальную ветку: проверка имени, затем наличие
// ветки (нет — ErrBranchMissing), затем git switch с --no-guess (не угадывать
// удалённую ветку) и --no-overwrite-ignore (не затирать игнорируемые файлы).
// Отказ git — *GitError с необработанным stderr.
func (r *Repo) SwitchBranch(ctx context.Context, name string) error {
	if err := r.CheckBranchName(ctx, name); err != nil {
		return err
	}
	ok, err := r.branchExists(ctx, name)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: %s", ErrBranchMissing, name)
	}
	res, err := r.hsGit(ctx, "switch", "--no-guess", "--no-overwrite-ignore", "--", name)
	if err != nil {
		return hsErr("switch branch", res, err)
	}
	return nil
}

// CreateBranch создаёт ветку от текущего HEAD и переключается на неё:
// проверка имени, затем занятость (есть — ErrBranchExists), затем
// git switch -c с --no-overwrite-ignore. Отказ git — *GitError.
func (r *Repo) CreateBranch(ctx context.Context, name string) error {
	if err := r.CheckBranchName(ctx, name); err != nil {
		return err
	}
	ok, err := r.branchExists(ctx, name)
	if err != nil {
		return err
	}
	if ok {
		return fmt.Errorf("%w: %s", ErrBranchExists, name)
	}
	res, err := r.hsGit(ctx, "switch", "--no-overwrite-ignore", "-c", name)
	if err != nil {
		return hsErr("create branch", res, err)
	}
	return nil
}
