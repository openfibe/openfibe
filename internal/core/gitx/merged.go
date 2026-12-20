package gitx

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// BaseBranch — базовая ветка: полный ref, отображаемое имя и имя без ремоута.
type BaseBranch struct {
	Ref   string // "refs/remotes/origin/main" или "refs/heads/main"
	Name  string // "origin/main" или "main"
	Short string // "main"
}

// mgSafeRev — ревизия как отдельный аргумент git: пустое значение или значение
// на «-» git прочёл бы как опцию, это *GitError.
func mgSafeRev(op, val string) error {
	if val == "" || strings.HasPrefix(val, "-") {
		return &GitError{Op: op, Err: fmt.Errorf("invalid revision %q", val)}
	}
	return nil
}

// commitExists — резолвится ли rev в коммит (rev-parse --verify -q); код выхода
// 1 при живом контексте — «коммита нет», любой другой отказ — *GitError.
func (r *Repo) commitExists(ctx context.Context, rev string) (bool, error) {
	res, err := r.hsGit(ctx, "rev-parse", "--verify", "-q", rev+"^{commit}")
	switch {
	case err == nil:
		return true, nil
	case res.ExitCode == 1 && ctx.Err() == nil:
		return false, nil
	}
	return false, hsErr("resolve ref", res, err)
}

// originHead — значение символьной ссылки refs/remotes/origin/HEAD: пустая
// строка без ошибки — «не задана» (код 1, пустой вывод, живой контекст) или
// ссылка не под refs/remotes/origin/; другой отказ — *GitError.
func (r *Repo) originHead(ctx context.Context) (string, error) {
	res, err := r.hsGit(ctx, "symbolic-ref", "-q", "refs/remotes/origin/HEAD")
	if err == nil {
		ref := strings.TrimSpace(string(res.Stdout))
		if !strings.HasPrefix(ref, "refs/remotes/origin/") {
			return "", nil
		}
		return ref, nil
	}
	if res.ExitCode == 1 && ctx.Err() == nil && len(res.Stdout) == 0 {
		return "", nil
	}
	return "", hsErr("read origin HEAD", res, err)
}

// DetectBase ищет базовую ветку: (1) origin/HEAD, если он задан и указывает на
// существующий коммит; (2) локальная main; (3) локальная master; (4) ничего —
// ok=false, err=nil.
func (r *Repo) DetectBase(ctx context.Context) (BaseBranch, bool, error) {
	ref, err := r.originHead(ctx)
	if err != nil {
		return BaseBranch{}, false, err
	}
	if ref != "" {
		exists, vErr := r.commitExists(ctx, ref)
		if vErr != nil {
			return BaseBranch{}, false, vErr
		}
		if exists {
			name := strings.TrimPrefix(ref, "refs/remotes/")
			return BaseBranch{Ref: ref, Name: name, Short: strings.TrimPrefix(name, "origin/")}, true, nil
		}
		// Висячий origin/HEAD — откат к локальным веткам.
	}
	for _, short := range []string{"main", "master"} {
		ref := "refs/heads/" + short
		exists, vErr := r.commitExists(ctx, ref)
		if vErr != nil {
			return BaseBranch{}, false, vErr
		}
		if exists {
			return BaseBranch{Ref: ref, Name: short, Short: short}, true, nil
		}
	}
	return BaseBranch{}, false, nil
}

// IsMerged — является ли head предком baseRef: merge-base --is-ancestor, код 0 —
// «слита», код 1 при живом контексте — «не слита», другой отказ — *GitError.
func (r *Repo) IsMerged(ctx context.Context, head, baseRef string) (bool, error) {
	const op = "check merged"
	if err := mgSafeRev(op, head); err != nil {
		return false, err
	}
	if err := mgSafeRev(op, baseRef); err != nil {
		return false, err
	}
	res, err := r.hsGit(ctx, "merge-base", "--is-ancestor", head, baseRef)
	switch {
	case err == nil:
		return true, nil
	case res.ExitCode == 1 && ctx.Err() == nil:
		return false, nil
	}
	return false, hsErr(op, res, err)
}

// mgParseCount — разбор вывода «rev-list --count»: число или *GitError.
func mgParseCount(op string, res proc.Result, err error) (int, error) {
	if err != nil {
		return 0, hsErr(op, res, err)
	}
	n, pErr := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if pErr != nil {
		return 0, &GitError{Op: op, Stderr: string(res.Stderr), Err: pErr}
	}
	return n, nil
}

// CountUnmerged — число коммитов head, которых нет в baseRef:
// rev-list --count <baseRef>..<head>.
func (r *Repo) CountUnmerged(ctx context.Context, head, baseRef string) (int, error) {
	const op = "count unmerged"
	if err := mgSafeRev(op, head); err != nil {
		return 0, err
	}
	if err := mgSafeRev(op, baseRef); err != nil {
		return 0, err
	}
	res, err := r.hsGit(ctx, "rev-list", "--count", baseRef+".."+head)
	return mgParseCount(op, res, err)
}

// CountUnreachable — число коммитов, достижимых из oid и ни из одной локальной
// ветки (и, при baseRef != "", ни из baseRef): rev-list --count <oid> --not
// --branches [<baseRef>]. Для отключённого HEAD.
func (r *Repo) CountUnreachable(ctx context.Context, oid, baseRef string) (int, error) {
	const op = "count unreachable"
	if err := mgSafeRev(op, oid); err != nil {
		return 0, err
	}
	args := []string{"rev-list", "--count", oid, "--not", "--branches"}
	if baseRef != "" {
		if err := mgSafeRev(op, baseRef); err != nil {
			return 0, err
		}
		args = append(args, baseRef)
	}
	res, err := r.hsGit(ctx, args...)
	return mgParseCount(op, res, err)
}
