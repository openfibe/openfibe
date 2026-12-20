package chat

import (
	"context"
	"encoding/hex"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

const noTaskToolchain = "cannot identify tests without a toolchain"

func taskGitNames(ctx context.Context, root string, args ...string) ([]string, error) {
	args = append([]string{"--no-optional-locks"}, args...)
	out, err := gitOut(ctx, root, nil, args...)
	if err != nil {
		return nil, fmt.Errorf("list task paths with git %s: %w", args[1], err)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}

func taskDiff(ctx context.Context, root string, revs ...string) ([]string, error) {
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--relative", "--no-renames", "--name-only", "-z"}
	return taskGitNames(ctx, root, append(append(args, revs...), "--", ".")...)
}

func outsideTask(names, paths []string) []string {
	var out []string
pathsLoop:
	for _, name := range names {
		for _, dir := range paths {
			if dir == "" || path.IsAbs(dir) || slices.Contains(strings.Split(dir, "/"), "..") {
				continue
			}
			dir = path.Clean(dir)
			if filepath.IsLocal(name) && (dir == "." || name == dir || strings.HasPrefix(name, dir+"/")) {
				continue pathsLoop
			}
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Состав коммитов проверяем от корня Git, даже если открыт подкаталог.
// Разницу слияния считаем от результата автоматического слияния (remerge).
func taskCommitPaths(ctx context.Context, root, base, head string) ([]string, error) {
	if base == head {
		return nil, nil
	}
	net, err := taskGitNames(ctx, root, "diff", "--no-relative", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-z", base, head, "--")
	if err != nil || len(net) == 0 {
		return nil, err
	}
	prefix, err := gitOut(ctx, root, nil, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, fmt.Errorf("resolve project path: %w", err)
	}
	dir := strings.TrimSuffix(string(prefix), "\n")
	// Git пропускает слияние трёх и более родителей в режиме remerge.
	multi, err := gitOut(ctx, root, nil, "rev-list", "--first-parent", "--min-parents=3", "-1", base+".."+head, "--")
	if err != nil {
		return nil, fmt.Errorf("inspect merge parents: %w", err)
	}
	if len(multi) > 0 {
		return nil, fmt.Errorf("cannot verify a merge with more than two parents, choose a base after %s", strings.TrimSpace(string(multi)))
	}
	touched, err := taskGitNames(ctx, root, "log", "--first-parent", "--diff-merges=remerge", "--format=", "--no-relative", "--no-renames", "--no-ext-diff", "--no-textconv", "--name-only", "-z", base+".."+head, "--")
	if err != nil {
		return nil, err
	}
	changed := make(map[string]bool, len(touched))
	for _, p := range touched {
		changed[p] = true
	}
	var paths []string
	for _, p := range net {
		if !changed[p] {
			continue
		}
		name, err := filepath.Rel(filepath.FromSlash(dir), filepath.FromSlash(p))
		if err != nil {
			return nil, fmt.Errorf("map commit path: %w", err)
		}
		paths = append(paths, filepath.ToSlash(name))
	}
	return paths, nil
}

func changedChecks(names []string, stages []config.Stage, isTest func(string) bool) []string {
	named := map[string]bool{}
	for _, stage := range stages {
		goTest := len(stage.Command) > 1 && path.Base(stage.Command[0]) == "go" && stage.Command[1] == "test"
		skip := false
		for i, arg := range stage.Command {
			if skip {
				skip = false
				continue
			}
			if goTest && i == 1 {
				continue
			}
			if goTest && strings.HasPrefix(arg, "-") {
				flag, _, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
				switch strings.TrimPrefix(flag, "test.") {
				case "run", "skip", "bench", "benchtime", "count", "timeout", "cpu", "parallel", "shuffle", "fuzz", "fuzztime", "fuzzminimizetime", "list", "tags", "vet", "covermode", "coverpkg", "ldflags", "gcflags", "p":
					skip = !inline
					continue
				}
			}
			if strings.HasPrefix(arg, "-") {
				_, value, ok := strings.Cut(arg, "=")
				if !ok {
					continue
				}
				arg = value
			}
			if arg != "" && !path.IsAbs(arg) {
				named[path.Join(stage.Dir, arg)] = true
			}
		}
	}
	var out []string
	for _, p := range names {
		if named[p] || isTest != nil && isTest(p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (r *TaskReadiness) inspectScope(ctx context.Context, root string, state gitx.State, paths []string, stages []config.Stage, isTest func(string) bool) error {
	if state == gitx.StateOutside {
		r.ChecksUnavailable = "cannot compare checks outside git"
		return nil
	}
	if state == gitx.StateEmpty {
		r.ChecksUnavailable = "cannot compare checks without a commit"
		r.issue(Blocked, "create a commit and choose a task base")
		return nil
	}
	head, err := gitOut(ctx, root, nil, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return fmt.Errorf("resolve task head: %w", err)
	}
	r.HeadSHA = strings.TrimSpace(string(head))
	local, err := taskDiff(ctx, root, r.HeadSHA)
	if err != nil {
		return err
	}
	fresh, err := taskGitNames(ctx, root, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	r.UncommittedOutside = outsideTask(append(local, fresh...), paths)
	_, decodeErr := hex.DecodeString(r.BaseSHA)
	if decodeErr != nil || len(r.BaseSHA) != len(r.HeadSHA) {
		r.ChecksUnavailable = "cannot compare checks without a task base"
		r.issue(Blocked, "choose a valid task base commit")
		return nil
	}
	ancestor, err := gitx.NewRepo(root).IsMerged(ctx, r.BaseSHA, r.HeadSHA)
	if err != nil || !ancestor {
		r.ChecksUnavailable = "cannot compare checks against an unavailable or unrelated base"
		r.issue(Blocked, "choose a task base that is an ancestor of HEAD")
		return nil
	}
	commits, err := taskCommitPaths(ctx, root, r.BaseSHA, r.HeadSHA)
	if err != nil {
		return err
	}
	r.scopeChecked = true
	r.ExtraPaths = outsideTask(commits, paths)
	if len(r.ExtraPaths) > 0 {
		r.issue(Incomplete, "remove out-of-scope changes or extend task paths, or move the task base to HEAD after a fast-forward: "+strings.Join(r.ExtraPaths, ", "))
	}
	if isTest == nil {
		r.ChecksUnavailable = noTaskToolchain
	}
	changes, err := taskDiff(ctx, root, r.BaseSHA)
	if err != nil {
		r.ChecksUnavailable = "cannot compare checks with the task base"
		r.Warnings = append(r.Warnings, err.Error())
		return nil
	}
	r.ChangedChecks = changedChecks(append(changes, fresh...), stages, isTest)
	return nil
}
