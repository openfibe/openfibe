package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

type PlanCommit struct {
	Head, Branch, Diff, Token, Commit string
	Paths                             []string
}

func (s *Service) CommitPlan(ctx context.Context, id, token string) (out PlanCommit, err error) {
	d, err := s.lock(ctx, id)
	if err != nil {
		return out, err
	}
	defer d.mu.Unlock()
	if why, e := s.treeBusy(ctx, d); e != nil || why != "" {
		return out, errors.Join(e, errorIf(why))
	}
	r, err := s.SpecStatus(ctx, id)
	if err != nil {
		return out, err
	}
	if r.Change == "" || r.State == "active" || r.State == "checking" || r.State == "cancelled" {
		return out, errors.New("select a plan awaiting review")
	}
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return out, err
	}
	if t.State != "ready" || t.Branch != "fibe/session-"+id {
		return out, errors.New("use the registered chat branch")
	}
	release, err := s.copyLock(ctx, t.Root)
	if err != nil {
		return out, err
	}
	defer release()
	x, err := gitx.VerifyPersistent(ctx, t.Root, expected(t))
	if err != nil {
		return out, err
	}
	out.Head, out.Branch = x.Head, t.Branch
	index, err := gitOut(ctx, t.Path, nil, "ls-files", "--stage", "-z")
	if err != nil {
		return out, err
	}
	staged, err := taskGitNames(ctx, t.Root, "diff", "--cached", "--name-only", "--no-renames", "--relative", "-z", "HEAD", "--", ".")
	if err != nil {
		return out, err
	}
	dirty, err := taskGitNames(ctx, t.Root, "ls-files", "--modified", "--others", "--exclude-standard", "--deduplicate", "-z", "--", ".")
	if err != nil {
		return out, err
	}
	dir, err := os.OpenRoot(t.Root)
	if err != nil {
		return out, err
	}
	defer dir.Close()
	for _, name := range dirty {
		if !specArtifact(r.Change, name) {
			continue
		}
		if slices.Contains(staged, name) {
			return out, fmt.Errorf("resolve staged edits to %s", name)
		}
		body, e := specRead(dir, name)
		if e != nil {
			if !errors.Is(e, os.ErrNotExist) || name == taskFile(r.Change) || strings.HasSuffix(name, "/proposal.md") {
				return out, e
			}
			// Разрешаем удаление только обычного файла из проверяемого коммита.
			raw, err := gitOut(ctx, t.Root, nil, "--literal-pathspecs", "ls-tree", "HEAD", "--", name)
			if err != nil || !strings.HasPrefix(string(raw), "100") {
				return out, errors.Join(err, fmt.Errorf("verify deleted plan file %q", name))
			}
		}
		diff, e := gitOut(ctx, t.Root, nil, "--literal-pathspecs", "diff", "--relative", "--no-ext-diff", "--no-textconv", "--no-color", "HEAD", "--", name)
		if e != nil {
			return out, e
		}
		if sensitiveReviewData.Match(diff) {
			return out, fmt.Errorf("exclude sensitive plan diff %q", name)
		}
		if len(diff) == 0 {
			out.Diff += fmt.Sprintf("new file %s\n+%s\n", name, strings.ReplaceAll(body, "\n", "\n+"))
		} else {
			out.Diff += string(diff)
		}
		out.Paths = append(out.Paths, name)
	}
	if len(out.Paths) == 0 {
		return out, errors.New("no eligible plan edits")
	}
	if err = s.followScope(ctx, id, out.Paths); err != nil {
		return out, err
	}
	out.Token = specHash([]any{out, r.Revision, index, t})
	if token == "" {
		return out, nil
	}
	if token != out.Token {
		return out, errors.New("plan or index changed, review the diff again")
	}
	if r.State == "consent" || r.State == "approved" {
		if _, e := s.opts.Store.UpdateSpec(ctx, id, r.Change, r.Revision, func(v *history.SpecReview) error {
			v.Interrupt("stale", "preview the revised plan before requesting review")
			return nil
		}); e != nil {
			return out, e
		}
	}
	out.Commit, err = gitx.CommitStep(ctx, t.Root, t.Branch, "Revise OpenSpec plan "+r.Change, out.Paths)
	return out, err
}
