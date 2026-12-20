package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// transfer — просмотр и применение результата копии в источник (design §3).
// Журнал — ссылка refs/fibe/pending/<id> на подтверждённое дерево копии и поле
// Pending привязки: до записи файлов, снимается после успеха или отката.
func (s *Service) transfer(ctx context.Context, t history.Tree, action, token string) (TreeView, error) {
	v := viewOf(t)
	src, err := gitx.InspectCheckout(ctx, t.Source)
	if err != nil {
		return v, err
	}
	dst, err := gitx.VerifyPersistent(ctx, t.Root, expected(t))
	if err != nil {
		return v, err
	}
	if src.Common != t.Common || src.Prefix != dst.Prefix || src.Top == dst.Top {
		return v, errors.New("source worktree changed")
	}
	v.SourceBranch = src.Branch
	if t.Pending != "" {
		if action != "retry" {
			return v, errors.New("a transfer to the project was interrupted: check it before continuing")
		}
		return s.recoverTransfer(ctx, t, false)
	}
	if action != "preview" && action != "apply" {
		return v, errors.New("unknown worktree action")
	}
	delta, err := localDelta(ctx, t.Root, t.Baseline)
	if err != nil {
		return v, err
	}
	// Неотслеживаемые файлы копии входят в кандидаты всегда; переносятся только изменившиеся.
	changed, err := treePatch(ctx, t.Root, t.Baseline, delta.Tree)
	if err != nil {
		return v, err
	}
	preview, err := gitOut(ctx, t.Root, nil, "diff", "--no-renames", "--relative", "--no-ext-diff", "--no-textconv", t.Baseline, delta.Tree, "--", ".")
	if err != nil {
		return v, err
	}
	v.Paths, v.Diff, v.Skipped = changed.Paths, string(preview), delta.Skipped
	if len(changed.Patch) == 0 {
		if action == "apply" {
			return v, errors.New("transfer preview expired, refresh and retry")
		}
		return v, nil
	}
	if err = checkTreePaths(t.Source, changed.Paths); err != nil {
		return v, err
	}
	existing, err := diskTree(ctx, t.Source, t.Baseline, changed.Paths)
	if err != nil || existing != t.Baseline {
		v.Reason = "source has conflicting changes, review " + strings.Join(changed.Paths, ", ")
		if err != nil {
			v.Reason += ": " + err.Error()
		}
		if action == "apply" {
			return v, errors.New(v.Reason)
		}
		return v, nil
	}
	index, err := gitOut(ctx, t.Source, nil, "ls-files", "-s", "-z")
	if err != nil {
		return v, err
	}
	own, err := gitOut(ctx, t.Root, nil, "ls-files", "-s", "-z")
	if err != nil {
		return v, err
	}
	v.Token = treeToken(t.ID, fmt.Sprint(t.Version), src.GitDir, src.Head, src.Branch, dst.Head, dst.Branch, delta.Token, string(index), string(own))
	if action == "preview" {
		return v, nil
	}
	if token != v.Token {
		return v, errors.New("transfer preview expired, refresh and retry")
	}
	t.PendingTransfer = &history.Transfer{GitDir: t.GitDir, Destination: src.GitDir, Branch: src.Branch, Before: src.Head, Tree: delta.Tree, Head: dst.Head, Paths: changed.Paths}
	t.Pending = delta.Tree
	if _, err = gitOut(ctx, t.Root, nil, "update-ref", "refs/fibe/pending/"+t.ID, t.Pending); err != nil {
		return v, err
	}
	if t, err = s.opts.Store.SaveTree(ctx, t); err != nil {
		_, cleanup := gitOut(context.WithoutCancel(ctx), t.Root, nil, "update-ref", "-d", "refs/fibe/pending/"+t.ID, t.Pending)
		return v, errors.Join(err, cleanup)
	}
	if err = applyTreePatch(ctx, t.Source, changed); err != nil {
		// Даже при немедленном откате нельзя затирать внешние правки.
		view, back := s.recoverTransfer(context.WithoutCancel(ctx), t, true)
		if back != nil {
			return view, errors.Join(err, fmt.Errorf("check the interrupted transfer: %w", back))
		}
		return view, fmt.Errorf("%w; the project folder was restored", err)
	}
	t.Baseline = t.Pending
	return s.synced(ctx, t)
}

// recoverTransfer разбирает прерванный перенос по путям: все пути в версии копии —
// перенос завершён; каждый путь в прежней версии или в версии копии — откат;
// путь с третьей версией — обе версии сохраняются, повтор заблокирован.
func (s *Service) recoverTransfer(ctx context.Context, t history.Tree, undo bool) (TreeView, error) {
	v := viewOf(t)
	changed, err := treePatch(ctx, t.Root, t.Baseline, t.Pending)
	if err != nil {
		return v, err
	}
	current, err := diskTree(ctx, t.Source, t.Baseline, changed.Paths)
	if err != nil {
		return v, err
	}
	fromBase, err := treePatch(ctx, t.Source, t.Baseline, current, changed.Paths...)
	if err != nil {
		return v, err
	}
	fromPending, err := treePatch(ctx, t.Source, t.Pending, current, changed.Paths...)
	if err != nil {
		return v, err
	}
	var foreign []string
	for _, p := range fromBase.Paths {
		if slices.Contains(fromPending.Paths, p) {
			foreign = append(foreign, p)
		}
	}
	switch {
	case len(foreign) > 0:
		v.State = "interrupted"
		v.Reason = "changed outside the transfer: " + strings.Join(foreign, ", ") + ". The chat version stays in the chat copy; resolve the files by hand and check again"
		return v, errors.New(v.Reason)
	case !undo && len(fromPending.Paths) == 0:
		t.Baseline = t.Pending
		return s.synced(ctx, t)
	}
	// Откатываем только проверенные пути из этого же снимка.
	if len(fromBase.Paths) > 0 {
		back, err := treePatch(ctx, t.Source, current, t.Baseline, fromBase.Paths...)
		if err != nil {
			return v, err
		}
		if err := applyTreePatch(ctx, t.Source, back); err != nil {
			return v, err
		}
	}
	view, err := s.synced(ctx, t)
	view.Reason = "the interrupted transfer was undone: review the changes and apply them again"
	return view, err
}

func (s *Service) synced(ctx context.Context, t history.Tree) (TreeView, error) {
	if _, err := gitOut(ctx, t.Root, nil, "update-ref", "refs/fibe/chat/"+t.ID, t.Baseline); err != nil {
		return viewOf(t), err
	}
	var proof *history.Transfer
	if t.Pending == t.Baseline {
		proof = t.PendingTransfer
	}
	t.PendingTransfer = nil
	t.Pending = ""
	t, err := s.opts.Store.SaveTransfer(ctx, t, proof)
	if err == nil {
		_, err = gitOut(ctx, t.Root, nil, "update-ref", "-d", "refs/fibe/pending/"+t.ID)
	}
	return viewOf(t), err
}
