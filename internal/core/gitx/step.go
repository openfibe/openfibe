package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var ErrWrongBranch = errors.New("the chat copy is on a different branch")

// stepPaths возвращает пути от каталога проекта, включая обе стороны переименования.
func stepPaths(ctx context.Context, root string) (map[string]bool, error) {
	status, err := treeGit(ctx, root, "--no-optional-locks", "status", "--porcelain=v1", "--no-renames", "-z", "-uall", "--", ".")
	if err != nil {
		return nil, err
	}
	prefix, err := treeGit(ctx, root, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, err
	}
	paths := map[string]bool{}
	for _, line := range strings.Split(status, "\x00") {
		if len(line) < 4 || !strings.HasPrefix(line[3:], prefix) {
			continue
		}
		name := strings.TrimPrefix(line[3:], prefix)
		paths[name] = line[:2] == "??"
	}
	return paths, nil
}

// CheckRecoveryIndex не позволяет доработке перезаписать изменения
// индекса, даже если содержимое на диске совпадает с HEAD.
func CheckRecoveryIndex(ctx context.Context, top string) error {
	if err := checkIndexVisibility(ctx, top); err != nil {
		return err
	}
	staged, err := treeGit(ctx, top, "--no-optional-locks", "diff", "--cached", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", "HEAD", "--")
	if err != nil {
		return fmt.Errorf("check staged recovery files: %w", err)
	}
	if staged != "" {
		return fmt.Errorf("review staged files before recovery: %s", strings.ReplaceAll(strings.TrimSuffix(staged, "\x00"), "\x00", ", "))
	}
	return nil
}

// CommitStep не использует чужие записи индекса даже при частичной индексации.
func CommitStep(ctx context.Context, root, branch, message string, paths []string) (sha string, err error) {
	if len(paths) == 0 || strings.TrimSpace(message) == "" {
		return "", errors.New("provide a commit message and changed paths")
	}
	changed, err := stepPaths(ctx, root)
	if err != nil {
		return "", err
	}
	var fresh []string
	for _, p := range paths {
		newFile, ok := changed[p]
		if !ok || !filepath.IsLocal(p) || p != filepath.Clean(p) {
			return "", fmt.Errorf("expected a changed file: %q", p)
		}
		st, e := os.Lstat(filepath.Join(root, p))
		if e != nil && !os.IsNotExist(e) {
			return "", fmt.Errorf("inspect %s: %w", p, e)
		}
		if e == nil && st.IsDir() {
			return "", fmt.Errorf("cannot commit directory %q", p)
		}
		if newFile {
			fresh = append(fresh, p)
		}
	}
	args := []string{"--literal-pathspecs"}
	for _, setting := range []string{"user.name", "user.email"} {
		v, e := treeGit(ctx, root, "config", "--get", setting)
		if e != nil || strings.TrimSpace(v) == "" {
			v = "openfibe"
			if setting == "user.email" {
				v += "@localhost"
			}
			args = append(args, "-c", setting+"="+v)
		}
	}
	current, e := treeGit(ctx, root, "symbolic-ref", "-q", "HEAD")
	if e != nil || branch == "" || current != "refs/heads/"+branch {
		return "", errors.Join(ErrWrongBranch, e)
	}
	if len(fresh) > 0 {
		if _, err = treeGit(ctx, root, append([]string{"--literal-pathspecs", "add", "-N", "--"}, fresh...)...); err != nil {
			return "", err
		}
	}
	args = append(args, "commit", "--only", "-m", message, "--")
	if _, err = treeGit(ctx, root, append(args, paths...)...); err != nil {
		if len(fresh) > 0 {
			_, undo := treeGit(context.WithoutCancel(ctx), root, append([]string{"--literal-pathspecs", "reset", "-q", "HEAD", "--"}, fresh...)...)
			err = errors.Join(err, undo)
		}
		return "", err
	}
	return treeGit(context.WithoutCancel(ctx), root, "rev-parse", "HEAD")
}
