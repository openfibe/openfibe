package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

func specHash(v any) string { return fmt.Sprintf("%x", sha256.Sum256(mustJSON(v))) }

func specArtifact(change, name string) bool {
	prefix := "openspec/changes/" + change + "/"
	if change == "" || strings.EqualFold(change, "archive") || strings.ContainsAny(change, "/\\") || !fs.ValidPath(name) || protectedStepPath(name) || !strings.HasPrefix(name, prefix) {
		return false
	}
	rel := strings.TrimPrefix(name, prefix)
	return rel == "proposal.md" || rel == "design.md" || rel == "tasks.md" || strings.HasPrefix(rel, "specs/") && strings.HasSuffix(rel, "/spec.md")
}

var sensitiveReviewData = regexp.MustCompile("(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:api[_-]?key|password|access[_-]?token)\\s*[:=]\\s*[\"']?[a-z0-9_./+-]{12,})")

func specRead(dir *os.Root, name string) (string, error) {
	if !fs.ValidPath(name) || strings.Contains(name, "\\") || protectedStepPath(name) {
		return "", fmt.Errorf("exclude unsafe file %q", name)
	}
	ok, err := inputDirectory(dir, path.Dir(name), map[string]bool{".": true})
	if err != nil || !ok {
		return "", fmt.Errorf("check directory for %q", name)
	}
	info, err := dir.Lstat(name)
	if err != nil {
		return "", fmt.Errorf("inspect review file %q: %w", name, err)
	}
	if !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return "", fmt.Errorf("check type and size of %q", name)
	}
	data, err := dir.ReadFile(name)
	if err != nil {
		return "", fmt.Errorf("read review file %q: %w", name, err)
	}
	if !utf8.Valid(data) || sensitiveReviewData.Match(data) {
		return "", fmt.Errorf("exclude binary or sensitive file %q", name)
	}
	return string(data), nil
}

type specPackage struct {
	Plan, Requirements, Evidence map[string]string
	Missing                      []string
	Previous                     []history.SpecCall
	Patch                        string
}

func reviewBranch(ctx context.Context, root string, tree history.Tree) (string, error) {
	state, err := gitx.StateOf(ctx, root)
	if err != nil || state == gitx.StateOutside {
		return "", err
	}
	branches, err := gitx.NewRepo(root).LocalBranches(ctx)
	if err != nil {
		return "", fmt.Errorf("list integration branches: %w", err)
	}
	for _, b := range branches {
		if b.Name == "dev" && tree.Branch != "dev" {
			return b.Name, nil
		}
	}
	return tree.BaseBranch, nil
}

func specBase(ctx context.Context, root string, t history.Tree, r history.SpecReview) (history.SpecAttempt, gitx.State, error) {
	a := history.SpecAttempt{Generation: t.Version, Branch: r.Branch, Method: r.Method, Authors: r.Authors}
	state, err := gitx.StateOf(ctx, root)
	if err != nil {
		return a, state, err
	}
	if state == gitx.StateOutside {
		if r.Method != "direct" || r.Branch != "" || t.GitDir != "" {
			return a, state, errors.New("select direct work without an integration branch for a shared folder")
		}
		return a, state, nil
	}
	if t.GitDir != "" {
		if _, err = gitx.VerifyPersistent(ctx, root, expected(t)); err != nil {
			return a, state, err
		}
	}
	a.Head = userHead(ctx, root)
	repo := gitx.NewRepo(root)
	branches, err := repo.LocalBranches(ctx)
	if err != nil {
		return a, state, err
	}
	for _, b := range branches {
		if b.Name == r.Branch && b.Name != t.Branch {
			a.BranchSHA = b.SHA
		}
	}
	if a.BranchSHA == "" || a.Head == "" {
		return a, state, errors.New("select an existing local integration branch")
	}
	merged, err := repo.IsMerged(ctx, a.BranchSHA, a.Head)
	if err != nil {
		return a, state, err
	}
	if !merged {
		return a, state, fmt.Errorf("update the chat copy first, it does not include %s at %s", r.Branch, a.BranchSHA)
	}
	return a, state, nil
}

func specPlan(ctx context.Context, root string, r history.SpecReview) (specPackage, string, error) {
	p := specPackage{Plan: map[string]string{}, Requirements: map[string]string{}, Evidence: map[string]string{}, Previous: r.Objections}
	if !specArtifact(r.Change, taskFile(r.Change)) {
		return p, "", errors.New("choose an active OpenSpec change")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return p, "", fmt.Errorf("open review root: %w", err)
	}
	defer dir.Close()
	base := path.Dir(taskFile(r.Change))
	err = fs.WalkDir(dir.FS(), base, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("remove symlink %q from the plan", name)
		}
		if d.IsDir() || !specArtifact(r.Change, name) {
			return nil
		}
		v, err := specRead(dir, name)
		if err != nil {
			return err
		}
		p.Plan[name] = v
		if strings.HasPrefix(name, base+"/specs/") {
			req := "openspec/" + strings.TrimPrefix(name, base+"/")
			if _, e := dir.Lstat(req); errors.Is(e, fs.ErrNotExist) {
				p.Missing = append(p.Missing, req)
			} else {
				v, e := specRead(dir, req)
				if e != nil {
					return e
				}
				p.Requirements[req] = v
			}
		}
		return nil
	})
	if err != nil {
		return p, "", fmt.Errorf("inspect spec plan: %w", err)
	}
	if p.Plan[base+"/proposal.md"] == "" || p.Plan[taskFile(r.Change)] == "" {
		return p, "", errors.New("include proposal.md and tasks.md in the change")
	}
	normalized := maps.Clone(p.Plan)
	normalized[taskFile(r.Change)] = regexp.MustCompile("(?m)^([ \\t]*[-*+][ \\t]+)\\[[ xX]\\]([ \\t]+)").ReplaceAllString(normalized[taskFile(r.Change)], "$1[ ]$2")
	return p, specHash(normalized), nil
}

func specEvidence(ctx context.Context, root string, inputs StageInputs, r history.SpecReview, head string, p *specPackage) error {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("open review evidence: %w", err)
	}
	defer dir.Close()
	selected := map[string]bool{}
	for _, name := range r.Extra {
		selected[name] = true
	}
	for name := range r.RejectedFiles {
		if _, ok := inputs.files[name]; ok {
			selected[name] = true
		}
	}
	refs := strings.Join(slices.Collect(maps.Values(p.Plan)), "\n") + "\n" + strings.Join(slices.Collect(maps.Values(p.Requirements)), "\n")
	symbols := regexp.MustCompile("\\b(?:[A-Z][a-z0-9]+[A-Z][a-zA-Z0-9_]*|[a-z][a-z0-9]+[A-Z][a-zA-Z0-9_]+)\\b").FindAllString(refs, -1)
	slices.Sort(symbols)
	symbols = slices.Compact(symbols)
	code := regexp.MustCompile("\\.(go|tsx?|jsx?|py|rs|java|c|cpp|h|rb|swift|kt|cs|vue|sql|xml)$")
	matchesPath := func(name string) bool {
		return strings.Contains(refs, name) || !strings.Contains(refs, "/"+path.Base(name)) && strings.Contains(refs, path.Base(name)) || strings.Contains(refs, "`"+path.Dir(name)+"/`")
	}
	// Удаление или переименование может скрыть свидетельство на диске.
	// Сверяем и прежнее содержимое изменённых файлов на базе исполнителя.
	if r.Method != "direct" {
		altered, e := taskGitNames(ctx, root, "diff", "--relative", "--no-renames", "--no-ext-diff", "--no-textconv", "--name-only", "--diff-filter=MDT", "-z", head, "--", ".")
		if e != nil {
			return e
		}
		for _, name := range altered {
			related := specArtifact(r.Change, name) || slices.Contains(p.Missing, name)
			if !related && code.MatchString(name) && !protectedStepPath(name) {
				related = matchesPath(name)
				if !related && len(symbols) > 0 {
					old, e := gitOut(ctx, root, nil, "cat-file", "blob", head+":./"+name)
					if e != nil {
						return fmt.Errorf("read committed evidence %q: %w", name, e)
					}
					body := string(old)
					related = slices.ContainsFunc(symbols, func(symbol string) bool { return strings.Contains(body, symbol) })
				}
			}
			if related {
				return fmt.Errorf("commit %s before reviewing the execution base", name)
			}
		}
	}
	for name := range inputs.files {
		if e := ctx.Err(); e != nil {
			return e
		}
		if strings.HasPrefix(name, "openspec/") || protectedStepPath(name) || !code.MatchString(name) {
			continue
		}
		if matchesPath(name) {
			selected[name] = true
			continue
		}
		if len(symbols) == 0 {
			continue
		}
		v, e := specRead(dir, name)
		if e != nil {
			continue
		}
		for _, symbol := range symbols {
			if strings.Contains(v, symbol) {
				selected[name] = true
				break
			}
		}
	}
	// Для названных реализаций прикладываем и соответствующие тесты.
	for _, name := range slices.Collect(maps.Keys(selected)) {
		ext := path.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		for _, suffix := range []string{"_test", ".test", ".spec"} {
			test := stem + suffix + ext
			if _, ok := inputs.files[test]; ok {
				selected[test] = true
			}
		}
	}
	for name := range selected {
		if _, ok := inputs.files[name]; !ok {
			return fmt.Errorf("include a tracked or non-ignored file: %s", name)
		}
		v, e := specRead(dir, name)
		if e != nil {
			return e
		}
		p.Evidence[name] = v
	}
	if len(p.Evidence) == 0 {
		return errors.New("add relevant implementation and test paths to the review")
	}
	return nil
}

func (s *Service) specSnapshot(ctx context.Context, r history.SpecReview) (history.SpecAttempt, string, StageInputs, error) {
	var inputs StageInputs
	x, err := s.execution(ctx, r.Session, 0, 0)
	if err != nil {
		return history.SpecAttempt{}, "", inputs, err
	}
	t, err := s.opts.Store.Tree(ctx, r.Session)
	if err != nil {
		return history.SpecAttempt{}, "", inputs, err
	}
	a, state, err := specBase(ctx, x.Repo, t, r)
	if err != nil {
		return a, "", inputs, err
	}
	inputs, err = captureFiles(ctx, x.Repo, state, true)
	if err != nil {
		return a, "", inputs, err
	}
	a.Inputs = inputs.Hash
	p, plan, err := specPlan(ctx, x.Repo, r)
	if err != nil {
		return a, "", inputs, err
	}
	a.Plan, a.Requirements = plan, specHash([]any{p.Requirements, p.Missing})
	if r.RejectedPlan == plan {
		changed := false
		for name, old := range r.RejectedFiles {
			if specHash(inputs.files[name]) != old {
				changed = true
			}
		}
		if !changed {
			return a, "", inputs, errors.New("resolve the outstanding findings in the plan or affected files first")
		}
	}
	if err = specEvidence(ctx, x.Repo, inputs, r, a.Head, &p); err != nil {
		return a, "", inputs, err
	}
	for _, files := range []map[string]string{p.Plan, p.Requirements, p.Evidence} {
		for _, name := range slices.Sorted(maps.Keys(files)) {
			if _, ok := inputs.files[name]; !ok {
				return a, "", inputs, fmt.Errorf("check ignored or unavailable review input %q", name)
			}
			a.Files = append(a.Files, name)
		}
	}
	if r.Method != "direct" {
		_, dirty, e := projectBase(ctx, x.Repo)
		if e != nil {
			return a, "", inputs, e
		}
		for _, name := range dirty {
			if r.Method == "follow" || slices.Contains(a.Files, name) || slices.Contains(p.Missing, name) {
				return a, "", inputs, fmt.Errorf("commit %s before reviewing the execution base", name)
			}
		}
		a.Inputs = a.Head
	}
	if r.Pending != nil {
		f := *r.Pending
		m, e := s.checkFollow(ctx, r.Session, &f)
		if e != nil || m.task != f.Task || r.Pending.GitDir != t.GitDir {
			return a, "", inputs, errors.Join(e, errors.New("check the pending carry request and task"))
		}
	}
	target := r.TargetRun
	if r.Pending != nil {
		target = r.Pending.Selected
	}
	if target != 0 {
		run, e := s.opts.Store.GetRun(ctx, r.Session, target)
		if e != nil {
			return a, "", inputs, e
		}
		if !winner(run) {
			return a, "", inputs, errors.New("choose a finished judged winner")
		}
		res, diff, e := prepareWinner(ctx, x, run)
		if e != nil {
			return a, "", inputs, e
		}
		if safe, excluded := splitStepPaths(res.Files); len(safe) == 0 || len(excluded) > 0 || run.Applied {
			return a, "", inputs, errors.New("check the selected patch and its paths")
		}
		if !utf8.Valid(diff) || sensitiveReviewData.Match(diff) {
			return a, "", inputs, errors.New("exclude sensitive or binary patch data")
		}
		a.Selected = run.ID
		p.Patch = fmt.Sprintf("run %d base %s\n%s", run.ID, run.Base, diff)
		a.Patch = specHash(p.Patch)
	}
	again, e := captureFiles(ctx, x.Repo, state, true)
	if e != nil {
		return a, "", inputs, e
	}
	if again.Hash != inputs.Hash {
		return a, "", inputs, errors.New("files changed during review preparation")
	}
	last, e := specBaseCheck(ctx, x.Repo, t, r, a)
	if e != nil || !last {
		return a, "", inputs, errors.Join(e, errors.New("project base changed during review preparation"))
	}
	raw, err := json.Marshal(p)
	a.Bytes = len(raw)
	return a, string(raw), inputs, err
}

func specBaseCheck(ctx context.Context, root string, t history.Tree, r history.SpecReview, a history.SpecAttempt) (bool, error) {
	current, _, err := specBase(ctx, root, t, r)
	return current.Head == a.Head && current.BranchSHA == a.BranchSHA, err
}
