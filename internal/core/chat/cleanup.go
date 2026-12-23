package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/runs"
)

func (s *Service) confirmTransfers(ctx context.Context, t history.Tree, src gitx.Checkout, head string) error {
	proofs, err := s.opts.Store.Transfers(ctx, t.ID)
	if err != nil {
		return err
	}
	if len(proofs) == 0 {
		return errors.New("merge the chat branch or transfer and commit its changes first")
	}
	all := map[string]bool{}
	for _, p := range proofs {
		if p.GitDir != t.GitDir || p.Destination != src.GitDir || p.Branch != src.Branch {
			return errors.New("transfer destination changed")
		}
		ok, err := gitx.NewRepo(t.Source).IsMerged(ctx, p.Before, src.Head)
		if err != nil || !ok {
			return errors.Join(err, errors.New("transfer destination history changed"))
		}
		for _, name := range p.Paths {
			all[name] = true
		}
	}
	last := proofs[len(proofs)-1]
	if last.Tree != t.Baseline {
		return errors.New("missing final transfer record")
	}
	changed, err := taskDiff(ctx, t.Source, last.Tree, head)
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		return fmt.Errorf("changes since transfer: %s", strings.Join(changed, ", "))
	}
	diff, err := taskDiff(ctx, t.Source, last.Tree, src.Head)
	if err != nil {
		return err
	}
	missing := slices.DeleteFunc(diff, func(p string) bool { return !all[p] })
	if len(missing) > 0 {
		return fmt.Errorf("commit transferred paths first: %s", strings.Join(missing, ", "))
	}
	if last.Before == src.Head {
		return fmt.Errorf("commit transfer in %s first: %s", src.Branch, strings.Join(last.Paths, ", "))
	}
	return nil
}

func (s *Service) cleanupPlan(ctx context.Context, t history.Tree, archive string, old history.Cleanup) (history.Cleanup, error) {
	p := history.Cleanup{ID: t.ID, Source: t.Source, Path: t.Path, Branch: t.Branch, GitDir: t.GitDir, Version: t.Version, Archive: archive}
	if t.Pending != "" || t.GitDir == "" || t.Branch != "fibe/session-"+t.ID || t.Path == t.Source || old.Complete {
		return p, errors.New("no eligible chat copy")
	}
	_, children, err := s.related(ctx, t)
	if err != nil {
		return p, err
	}
	if len(children) > 0 {
		return p, fmt.Errorf("dependent worktrees: %v", children)
	}
	src, err := gitx.InspectCheckout(ctx, t.Source)
	if err != nil {
		return p, err
	}
	if real, e := filepath.EvalSymlinks(t.Source); e != nil || real != t.Source || src.Branch == "HEAD" || src.Common != t.Common || src.Top == t.Path || src.Branch == t.Branch || t.SourceGitDir != "" && src.GitDir != t.SourceGitDir {
		return p, errors.New("check source worktree and local target branch")
	}
	p.Target, p.TargetSHA, p.Destination = src.Branch, src.Head, src.GitDir
	repo := gitx.NewRepo(t.Source)
	trees, err := repo.Worktrees(ctx)
	if err != nil {
		return p, err
	}
	occupied := map[string]bool{}
	for _, w := range trees {
		if w.Path != t.Path {
			occupied[w.Branch] = true
		}
	}
	if _, e := os.Lstat(t.Path); os.IsNotExist(e) && old.ID != "" {
		if _, e = os.Lstat(t.GitDir); !os.IsNotExist(e) || old.GitDir != t.GitDir || old.Path != t.Path || old.Destination != src.GitDir || old.Target != p.Target || old.TargetSHA != p.TargetSHA {
			return p, errors.New("cannot verify interrupted cleanup")
		}
		p.Removed = true
		p.Head = old.Head
		p.Archive = old.Archive
		p.Deleted = s.recoverCleanup(ctx, old).Deleted
	} else {
		if t.State != "ready" || old.Removed {
			return p, errors.New("chat copy is unavailable")
		}
		got, err := gitx.CheckRemoval(ctx, t.Root, expected(t))
		if err != nil {
			return p, err
		}
		if got.Prefix != src.Prefix {
			return p, errors.New("source path changed")
		}
		p.Head = got.Head
	}
	follow, err := s.opts.Store.Follow(ctx, t.ID)
	if err != nil {
		return p, err
	}
	if follow.Archive != nil {
		included, e := repo.IsMerged(ctx, follow.Archive.Commit, p.Head)
		if e != nil || !included {
			return p, errors.Join(e, errors.New("the chat branch no longer includes the reviewed archive"))
		}
	}
	merged, err := repo.IsMerged(ctx, p.Head, p.TargetSHA)
	if err != nil {
		return p, err
	}
	p.Method = "merge"
	if !merged {
		if err = s.confirmTransfers(ctx, t, src, p.Head); err != nil {
			return p, err
		}
		p.Method = "patch"
	}
	records, err := s.opts.Store.Runs(ctx, t.ID)
	if err != nil {
		return p, err
	}
	ids := map[string]bool{}
	candidates := map[string]string{t.Branch: p.Head}
	for i, r := range records {
		if unfinished(r) {
			return p, fmt.Errorf("finish swarm run %d first", r.ID)
		}
		if r.ID <= t.OldRun {
			continue
		}
		if r.RunDir != "" {
			if r.TaskID == "" || !filepath.IsLocal(r.TaskID) || filepath.Base(r.TaskID) != r.TaskID || r.TaskID == "." || ids[r.TaskID] {
				return p, fmt.Errorf("check run %d directory", r.ID)
			}
			suffix := filepath.Join(".fibe", "runs", r.TaskID)
			if r.RunDir != filepath.Join(t.Root, suffix) && (old.ID == "" || r.RunDir != filepath.Join(old.Archive, suffix)) {
				return p, fmt.Errorf("run %d is outside the chat copy", r.ID)
			}
			ids[r.TaskID] = true
			records[i].RunDir = suffix
		}
		if r.GitDir == t.GitDir && winner(r) && r.ResultBranch == "refs/heads/fibe/"+r.TaskID && r.ResultSHA != "" {
			candidates["fibe/"+r.TaskID] = r.ResultSHA
		}
	}
	p.Runs = treeToken(string(mustJSON(records)))
	location := t.Root
	if p.Removed {
		location = p.Archive
	}
	p.Manifest, err = runs.ArchiveManifest(ctx, location, ids, "")
	if err != nil {
		return p, err
	}
	if !p.Removed && archive == old.Archive && old.ID != "" {
		archived, e := runs.ArchiveManifest(ctx, archive, ids, "")
		if e != nil || archived != p.Manifest {
			return p, errors.Join(e, errors.New("archive changed before cleanup"))
		}
	}
	if p.Removed && (p.Manifest != old.Manifest || p.Runs != old.Runs) {
		return p, errors.New("archive or run history changed")
	}
	branches, err := repo.LocalBranches(ctx)
	if err != nil {
		return p, err
	}
	for _, b := range branches {
		if !strings.HasPrefix(b.Name, "fibe/") {
			continue
		}
		branch := history.CleanupBranch{Name: b.Name, SHA: b.SHA}
		expected, owned := candidates[b.Name]
		switch {
		case !merged:
			branch.Reason = "patch transfer keeps all branches"
		case !owned:
			branch.Reason = "ownership or acceptance not confirmed"
		case b.Name == p.Target || occupied[b.Name]:
			branch.Reason = "branch is in use"
		case expected != b.SHA:
			branch.Reason = "branch tip changed"
		case p.Removed && !slices.Contains(old.Delete, branch):
			branch.Reason = "outside the remaining confirmed branches"
		default:
			inChat, e := repo.IsMerged(ctx, b.SHA, p.Head)
			if e != nil {
				return p, e
			}
			if !inChat {
				branch.Reason = "commit absent from chat history (patch only)"
			}
		}
		if branch.Reason == "" {
			p.Delete = append(p.Delete, branch)
		} else {
			p.Keep = append(p.Keep, branch)
		}
	}
	return p, nil
}

// CleanupCopy принимает только одноразовое подтверждение просмотра из окна.
func (s *Service) CleanupCopy(ctx context.Context, id, token string) (history.Cleanup, error) {
	var empty history.Cleanup
	d, err := s.lock(ctx, id)
	if err != nil {
		return empty, err
	}
	defer d.mu.Unlock()
	shown := d.cleanupPreview
	d.cleanupPreview = nil
	if d.follow.State != "done" {
		return empty, errors.New("finish the task list first")
	}
	if why, e := s.treeBusy(ctx, d); e != nil || why != "" {
		return empty, errors.Join(e, errorIf(why))
	}
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return empty, err
	}
	if t.ID != id || t.GitDir != d.follow.GitDir {
		return empty, errors.New("chat copy changed")
	}
	release, err := s.lockPaths(ctx, t.Source, t.Root)
	if err != nil {
		return empty, err
	}
	defer release()
	if t.Source != t.Project {
		unlock, e := s.lockParent(ctx, t, true)
		if e != nil {
			return empty, e
		}
		defer unlock()
	}
	old, err := s.opts.Store.Cleanup(ctx, id)
	if err != nil {
		return empty, err
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return empty, err
	}
	key := hex.EncodeToString(nonce[:])
	home, err := filepath.EvalSymlinks(s.opts.WorktreeRoot)
	if err != nil {
		return empty, err
	}
	archive := filepath.Join(home, "archives", treeToken(t.Project)[:24], id, key)
	if token != "" {
		if shown == nil || shown.Token != token {
			return empty, errors.New("refresh the cleanup preview")
		}
		archive = shown.Archive
	}
	p, err := s.cleanupPlan(ctx, t, archive, old)
	if err != nil {
		return empty, err
	}
	if token == "" {
		p.Token = key
		frozen := p
		frozen.Delete = slices.Clone(p.Delete)
		frozen.Keep = slices.Clone(p.Keep)
		frozen.Deleted = slices.Clone(p.Deleted)
		d.cleanupPreview = &frozen
		return p, nil
	}
	shown.Token = ""
	if !samePlan(p, *shown) {
		return empty, errors.New("cleanup preview expired, review again")
	}
	if !p.Removed {
		if err = s.archiveCopy(ctx, d, t, p); err != nil {
			return empty, err
		}
		want := expected(t)
		want.Head = p.Head
		err = gitx.RemoveConfirmed(ctx, t.Root, want, func() error {
			current, e := s.cleanupPlan(ctx, t, p.Archive, p)
			if e != nil {
				return e
			}
			if !samePlan(p, current) {
				return errors.New("cleanup changed during archiving")
			}
			return nil
		})
		if err != nil {
			return empty, err
		}
		p.Removed = true
	}
	ctx = context.WithoutCancel(ctx)
	if t.State != "removed" {
		t.State = "removed"
		t, err = s.opts.Store.SaveTree(ctx, t)
	}
	if err == nil {
		err = s.opts.Store.SaveCleanup(ctx, p, nil)
	}
	if err == nil {
		var refs []gitx.LocalBranch
		for _, b := range p.Delete {
			refs = append(refs, gitx.LocalBranch{Name: b.Name, SHA: b.SHA})
		}
		err = gitx.DeleteMerged(ctx, t.Source, gitx.LocalBranch{Name: p.Target, SHA: p.TargetSHA}, refs)
	}
	if err == nil {
		p.Complete = true
		p.Deleted = append(p.Deleted, p.Delete...)
		p.Delete = nil
	} else {
		p.Error = err.Error()
	}
	if e := s.opts.Store.SaveCleanup(ctx, p, nil); e != nil {
		p.Error = errors.Join(err, e).Error()
	}
	s.emit(d, Event{Kind: EventCleanup, Cleanup: &p})
	return p, nil
}

func samePlan(a, b history.Cleanup) bool { return string(mustJSON(a)) == string(mustJSON(b)) }

func (s *Service) archiveCopy(ctx context.Context, d *dialog, t history.Tree, p history.Cleanup) error {
	records, err := s.opts.Store.Runs(ctx, t.ID)
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	paths := map[int64]string{}
	for _, r := range records {
		if r.ID > t.OldRun && r.RunDir != "" {
			ids[r.TaskID] = true
			paths[r.ID] = filepath.Join(p.Archive, ".fibe", "runs", r.TaskID)
		}
	}
	base := filepath.Dir(p.Archive)
	home, err := filepath.EvalSymlinks(s.opts.WorktreeRoot)
	if err != nil {
		return err
	}
	dir, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer dir.Close()
	rel, err := filepath.Rel(home, base)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("unsafe archive path")
	}
	if err = dir.MkdirAll(rel, 0700); err != nil {
		return fmt.Errorf("create archive parent: %w", err)
	}
	if real, e := filepath.EvalSymlinks(base); e != nil || real != base || strings.HasPrefix(base, t.Path+"/") {
		return errors.New("unsafe archive destination")
	}
	if err = os.Mkdir(p.Archive, 0700); err != nil {
		return fmt.Errorf("reserve archive: %w", err)
	}
	tmp, err := os.MkdirTemp(p.Archive, ".staging-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	sum, err := runs.ArchiveManifest(ctx, t.Root, ids, tmp)
	if err != nil {
		return err
	}
	if sum != p.Manifest {
		return errors.New("artifacts changed while copying")
	}
	if len(ids) > 0 {
		if err = os.MkdirAll(filepath.Join(tmp, ".fibe", "runs"), 0700); err != nil {
			return err
		}
		if err = os.Rename(filepath.Join(tmp, ".fibe"), filepath.Join(p.Archive, ".fibe")); err != nil {
			return err
		}
	}
	sum, err = runs.ArchiveManifest(ctx, p.Archive, ids, "")
	if err != nil || sum != p.Manifest {
		return errors.Join(err, errors.New("archive verification failed"))
	}
	if err = s.opts.Store.SaveCleanup(ctx, p, paths); err != nil {
		return err
	}
	for _, r := range records {
		if path, ok := paths[r.ID]; ok {
			r.RunDir = path
			s.emit(d, Event{Kind: EventRun, Run: &r})
		}
	}
	return nil
}

// После сбоя только сверяем журнал с фактом. Удаление требует нового просмотра.
func (s *Service) recoverCleanup(ctx context.Context, p history.Cleanup) history.Cleanup {
	if p.ID == "" || p.Complete {
		return p
	}
	if p.Error == "" {
		p.Error = "cleanup interrupted, review remaining actions"
	}
	if _, e := os.Lstat(p.Path); !os.IsNotExist(e) {
		return p
	}
	if _, e := os.Lstat(p.GitDir); !os.IsNotExist(e) {
		return p
	}
	p.Removed = true
	refs, err := gitx.NewRepo(p.Source).LocalBranches(ctx)
	if err != nil {
		p.Error = err.Error()
		return p
	}
	var pending []history.CleanupBranch
	for _, b := range p.Delete {
		i := slices.IndexFunc(refs, func(ref gitx.LocalBranch) bool { return ref.Name == b.Name })
		switch {
		case i < 0:
			p.Deleted = append(p.Deleted, b)
		case refs[i].SHA != b.SHA:
			p.Keep = append(p.Keep, history.CleanupBranch{Name: b.Name, SHA: refs[i].SHA, Reason: "branch changed after interruption"})
		default:
			pending = append(pending, b)
		}
	}
	p.Delete = pending
	if len(pending) == 0 {
		p.Complete = true
		p.Error = ""
	}
	return p
}
