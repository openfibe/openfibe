package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

func (s *Service) archiveJournal(ctx context.Context, id string, ref history.TaskRef) (string, []string, error) {
	task, ok, err := s.opts.Store.ActiveTask(ctx, id)
	if err != nil {
		return "", nil, err
	}
	if !ok || task.ID != ref.TaskID || task.Policy.Version != ref.Version {
		return "", nil, errors.New("task or policy changed")
	}
	attempts, err := s.opts.Store.StageAttempts(ctx, id, task.ID)
	if err != nil {
		return "", nil, err
	}
	authors, err := s.opts.Store.TaskAuthors(ctx, id, task.ID)
	if err != nil {
		return "", nil, err
	}
	return specHash([]any{task.Policy, attempts, authors}), task.Policy.Paths, nil
}

func (s *Service) beginArchive(d *dialog, t history.Tree, f history.Follow) error {
	block := func(reason string) error { return s.saveFollow(d, pausedFollow(f, "finalization_blocked", reason)) }
	trusted, err := s.opts.Store.TrustedCLI(s.base)
	if err != nil {
		return block(err.Error())
	}
	if trusted == nil {
		return block("select and confirm the OpenSpec installation")
	}
	if f.CLI != nil && *trusted != *f.CLI {
		f.CLI = trusted
		return block("OpenSpec installation changed, check the selection and resume")
	}
	f.CLI = trusted
	perm := s.permissions(d.id)
	if perm == PermDeny || perm == PermSandbox {
		return block("allow the trusted OpenSpec command on the host")
	}
	if perm != PermAllow && d.archiveConsent != specHash([]any{f.Head, f.Task, f.CLI}) {
		return block("confirm the OpenSpec archive command")
	}
	d.archiveConsent = ""
	journal, paths, err := s.archiveJournal(s.base, d.id, f.Task)
	if err != nil {
		return block(err.Error())
	}
	scope, err := scopeForArchive(s.base, t, f.Change, paths)
	if err != nil {
		return block(err.Error())
	}
	ready, err := s.TaskReadiness(s.base, d.id)
	if err != nil || ready.Status != Complete || ready.HeadSHA != f.Head {
		return block("refresh the required checks")
	}
	proof := history.ArchiveProof{Session: d.id, Change: f.Change, Base: t.Base, Approved: f.Head, Task: f.Task, Inputs: ready.inputs, Journal: journal, Binding: specHash(t)}
	dir, err := os.MkdirTemp("", "openfibe-archive-")
	if err != nil {
		return block(err.Error())
	}
	if err = os.WriteFile(filepath.Join(dir, ".owner"), []byte(d.id), 0600); err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	f.ArchiveDir = dir
	f.Waiting = "validating and archiving " + f.Change
	if err = s.saveFollow(d, f); err != nil {
		return errors.Join(err, cleanArchiveTemp(d.id, dir))
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.Join(ErrClosed, cleanArchiveTemp(d.id, dir))
	}
	s.wg.Add(1)
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(s.base)
	d.gateCancel = cancel
	d.gateGeneration++
	generation := d.gateGeneration
	go func() {
		defer s.wg.Done()
		defer cancel()
		err := func() error {
			rel, e := filepath.Rel(t.Path, t.Root)
			if e != nil {
				return e
			}
			run := archiveRunner(ctx, t, filepath.Join(dir, "project", rel), *f.CLI)
			proof.Tree, proof.Commit, e = buildArchive(ctx, t, f, scope, dir, run)
			return e
		}()
		cleanupErr := cleanArchiveTemp(d.id, dir)
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.deleted {
			return
		}
		// За время работы CLI пользователь мог изменить лимит или остановить режим.
		current := d.follow
		if cleanupErr != nil {
			s.emit(d, Event{Kind: EventNotice, Notice: cleanupErr.Error()})
		} else if current.ArchiveDir == dir {
			current.ArchiveDir = ""
		}
		interrupted := generation != d.gateGeneration || ctx.Err() != nil
		if !interrupted {
			d.gateCancel = nil
		}
		if interrupted || current.State != "active" || d.follow.ArchiveDir != dir {
			if d.follow.ArchiveDir == dir {
				if cleanupErr != nil {
					current.Reason = cleanupErr.Error()
				}
				if e := s.saveFollow(d, current); e != nil {
					s.emit(d, Event{Kind: EventNotice, Notice: e.Error()})
				}
			}
			return
		}
		if current.Change != f.Change || current.Task != f.Task || current.Head != f.Head || current.Phase != f.Phase {
			err = errors.Join(err, errors.New("carry state changed, refresh the archive request"))
		}
		err = errors.Join(err, cleanupErr)
		f = current
		f.Waiting = ""
		if err == nil && (d.busy() || len(d.queue) > 0 || d.hold || s.permissions(d.id) != perm) {
			err = errors.New("the chat or command permission changed, resume when ready")
		}
		if err == nil {
			pathsNow, e := scopeForArchive(ctx, t, f.Change, paths)
			if e != nil || specHash(pathsNow) != specHash(scope) {
				err = errors.Join(e, errors.New("archive date or scope changed, resume to refresh"))
			}
		}
		if err == nil {
			f.Archive = &proof
			if err = s.saveFollow(d, f); err == nil {
				err = s.finishArchive(ctx, d, f)
			}
		} else {
			err = block(err.Error())
		}
		if err != nil {
			s.emit(d, Event{Kind: EventNotice, Notice: err.Error()})
		}
	}()
	return nil
}

func (s *Service) checkProof(ctx context.Context, t history.Tree, f history.Follow) error {
	p := f.Archive
	if p == nil || p.Commit == "" || p.Binding != specHash(t) || p.Session != t.ID || p.Change != f.Change || p.Base != t.Base || p.Task != f.Task {
		return errors.New("missing or stale archive proof")
	}
	if _, err := gitx.VerifyPersistent(ctx, t.Root, expected(t)); err != nil {
		return err
	}
	journal, _, err := s.archiveJournal(ctx, t.ID, f.Task)
	if err != nil || journal != p.Journal {
		return errors.Join(err, errors.New("review evidence changed"))
	}
	out, err := gitOut(ctx, t.Root, nil, "show", "-s", "--format=%P %T", p.Commit)
	if err != nil || strings.TrimSpace(string(out)) != p.Approved+" "+p.Tree {
		return errors.Join(err, errors.New("archive parent or tree changed"))
	}
	ok, err := gitx.NewRepo(t.Root).IsMerged(ctx, p.Base, p.Approved)
	if err != nil || !ok {
		return errors.Join(err, errors.New("reviewed commit does not include the base"))
	}
	return nil
}

func (s *Service) finishArchive(ctx context.Context, d *dialog, f history.Follow) error {
	block := func(err error) error { return s.saveFollow(d, pausedFollow(f, "finalization_blocked", err.Error())) }
	t, err := s.opts.Store.Tree(ctx, d.id)
	if err != nil {
		return block(err)
	}
	release, err := s.copyLock(ctx, t.Root)
	if err != nil {
		return block(err)
	}
	defer release()
	if err = s.checkProof(ctx, t, f); err != nil {
		return block(err)
	}
	p := f.Archive
	switch userHead(ctx, t.Root) {
	case p.Approved:
		if err = s.specGuard(ctx, d.id, "follow", false); err != nil {
			return block(err)
		}
		r, e := s.TaskReadiness(ctx, d.id)
		if e != nil || r.Status != Complete || r.inputs != p.Inputs {
			return block(errors.Join(e, errors.New("reviewed inputs changed")))
		}
		if err = forwardArchive(ctx, t.Path, t.Branch, p.Approved, p.Commit); err != nil {
			return block(err)
		}
	case p.Commit:
		if err = cleanHead(ctx, t.Path, t.Branch, p.Commit); err != nil {
			return block(err)
		}
	default:
		return block(errors.New("inspect unexpected chat branch head"))
	}
	f.State, f.Head, f.Reason, f.Code, f.Waiting = "done", p.Commit, "reviewed and archived", "", ""
	v, e := s.SpecStatus(ctx, d.id)
	if e != nil {
		return block(e)
	}
	if _, e = s.opts.Store.UpdateSpec(ctx, d.id, v.Change, v.Revision, func(r *history.SpecReview) error {
		r.State = "cancelled"
		r.Reason = "implementation complete"
		return nil
	}); e != nil {
		return block(e)
	}
	return s.saveFollow(d, f)
}

type ArchiveMerge struct {
	Branch, Expected, Current, Approved, Commit, Token, Reason string
	Merged                                                     bool
}

func (s *Service) MergeArchive(ctx context.Context, id, token string) (out ArchiveMerge, err error) {
	d, err := s.lock(ctx, id)
	if err != nil {
		return out, err
	}
	defer d.mu.Unlock()
	shown := d.mergePreview
	d.mergePreview = ""
	f := d.follow
	if f.State != "done" || f.Archive == nil {
		return out, errors.New("finish a reviewed archive first")
	}
	if why, e := s.treeBusy(ctx, d); e != nil || why != "" {
		return out, errors.Join(e, errorIf(why))
	}
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return out, err
	}
	release, err := s.lockPaths(ctx, t.Source, t.Root)
	if err != nil {
		return out, err
	}
	defer release()
	if t.Source != t.Project {
		unlock, e := s.lockParent(ctx, t, true)
		if e != nil {
			return out, e
		}
		defer unlock()
	}
	if err = s.checkProof(ctx, t, f); err != nil {
		return out, err
	}
	src, err := gitx.InspectCheckout(ctx, t.Source)
	if err != nil {
		return out, err
	}
	source, e := filepath.EvalSymlinks(t.Source)
	if e != nil {
		return out, fmt.Errorf("resolve archive destination: %w", e)
	}
	if source != t.Source || filepath.Join(src.Top, src.Prefix) != t.Source || filepath.Join(t.Path, src.Prefix) != t.Root || src.Top == t.Path || src.GitDir != t.SourceGitDir || src.Common != t.Common {
		return out, errors.New("source registration changed")
	}
	branches, err := gitx.NewRepo(t.Source).LocalBranches(ctx)
	if err != nil {
		return out, err
	}
	out = ArchiveMerge{Expected: t.Base, Approved: f.Archive.Approved, Commit: f.Archive.Commit}
	for _, b := range branches {
		if b.Name == "dev" || b.Name == t.BaseBranch && out.Branch == "" {
			out.Branch, out.Current = b.Name, b.SHA
		}
	}
	switch {
	case out.Branch == "":
		out.Reason = "no local dev or saved parent branch, merge manually"
	case out.Current == out.Commit:
		out.Merged = true
	case out.Current != out.Expected:
		out.Reason = "target moved from the original chat base"
	case src.Branch != out.Branch:
		out.Reason = "open " + out.Branch + " in the source and refresh"
	default:
		if e := cleanHead(ctx, t.Path, t.Branch, out.Commit); e != nil {
			return out, e
		}
		if e := cleanHead(ctx, src.Top, out.Branch, out.Current); e != nil {
			return out, e
		}
		out.Token = specHash([]any{out, f.Archive, src})
	}
	if token == "" {
		d.mergePreview = out.Token
		return out, nil
	}
	if shown != token || out.Token != token {
		return out, errors.New("archive merge preview changed, refresh before confirming")
	}
	if err = forwardArchive(ctx, src.Top, out.Branch, out.Expected, out.Commit); err != nil {
		return out, err
	}
	out.Merged = true
	return out, nil
}

func cleanArchiveTemp(id, dir string) error {
	if dir == "" {
		return nil
	}
	if filepath.Dir(dir) != filepath.Clean(os.TempDir()) || !strings.HasPrefix(filepath.Base(dir), "openfibe-archive-") {
		return fmt.Errorf("check temporary archive location %q", dir)
	}
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !st.IsDir() {
		return fmt.Errorf("cannot verify temporary archive folder %q", dir)
	}
	b, err := os.ReadFile(filepath.Join(dir, ".owner"))
	if err != nil || string(b) != id {
		return fmt.Errorf("cannot verify owner of %q", dir)
	}
	if err = os.RemoveAll(dir); err != nil {
		return fmt.Errorf("clean up archive folder: %w", err)
	}
	return nil
}
