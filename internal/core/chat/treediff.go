package chat

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// Индекс снимка всегда отдельный. Пользовательский индекс только читается.
func diskTree(ctx context.Context, root, base string, paths []string) (string, error) {
	tmp, err := os.MkdirTemp("", "fibe-chat-index-")
	if err != nil {
		return "", fmt.Errorf("create temporary index: %w", err)
	}
	defer os.RemoveAll(tmp)
	env := append(gitx.WorktreeEnv(), "GIT_INDEX_FILE="+filepath.Join(tmp, "index"))
	run := func(input []byte, args ...string) (string, error) {
		out, e := gitx.Run(ctx, root, env, input, args...)
		if e != nil {
			return "", fmt.Errorf("git %s: %w (%s)", args[0], e, out.Stderr)
		}
		return strings.TrimSpace(string(out.Stdout)), nil
	}
	if _, err = run(nil, "read-tree", base); err != nil {
		return "", err
	}
	if len(paths) > 0 {
		if err = checkTreePaths(root, paths); err != nil {
			return "", err
		}
		if _, err = run([]byte(strings.Join(paths, "\x00")+"\x00"), "update-index", "--add", "--remove", "-z", "--stdin"); err != nil {
			return "", err
		}
	}
	return run(nil, "write-tree")
}

func visibleTreePath(p string) bool {
	if !utf8.ValidString(p) || !filepath.IsLocal(p) || filepath.Clean(p) != p {
		return false
	}
	for _, part := range strings.Split(p, "/") {
		if strings.EqualFold(part, ".git") || strings.EqualFold(part, ".fibe") || tools.IsSecret(part) {
			return false
		}
	}
	return true
}

func checkTreePaths(root string, paths []string) error {
	if blocked := blockedParents(root, paths); len(blocked) > 0 {
		return fmt.Errorf("cannot transfer through %s", blocked[0])
	}
	for _, p := range paths {
		if !visibleTreePath(p) {
			return errors.New("cannot transfer a protected path")
		}
		st, err := os.Lstat(filepath.Join(root, p))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("inspect transfer path: %w", err)
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("cannot transfer non-regular file %s", p)
		}
	}
	return nil
}

type treeDelta struct {
	Paths             []string
	Skipped           []string // изменённые пути не обычного типа (ссылки и т. п.)
	Pairs             map[string]string
	Tree, Token, Diff string
	Patch             []byte
}

func treeToken(values ...string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(values, "\x00"))))
}

// Выбираем только известные пути относительно открытого подкаталога.
func localDelta(ctx context.Context, root, base string, selected []string) (treeDelta, error) {
	var d treeDelta
	d.Pairs = map[string]string{}
	changed, err := gitOut(ctx, root, nil, "diff", "--name-only", "-z", "--no-renames", "--relative", base, "--", ".")
	if err != nil {
		return d, err
	}
	added, err := gitOut(ctx, root, nil, "ls-files", "--others", "--exclude-standard", "-z", "--", ".")
	if err != nil {
		return d, err
	}
	unmerged, err := gitOut(ctx, root, nil, "ls-files", "-u", "-z", "--", ".")
	if err != nil {
		return d, err
	}
	if len(unmerged) > 0 {
		return d, errors.New("resolve unmerged files before transfer")
	}
	available := map[string]bool{}
	for _, raw := range [][]byte{changed, added} {
		for _, p := range strings.Split(string(raw), "\x00") {
			if p == "" || !visibleTreePath(p) || available[p] {
				continue
			}
			// Ссылка, каталог-подмодуль и прочие не обычные файлы не переносятся:
			// они названы отдельно и не мешают остальным путям.
			if st, err := os.Lstat(filepath.Join(root, p)); err == nil && !st.Mode().IsRegular() {
				if !slices.Contains(d.Skipped, p) {
					d.Skipped = append(d.Skipped, p)
				}
				continue
			}
			available[p] = true
		}
	}
	slices.Sort(d.Skipped)
	// Выявляем переименования по итоговому содержимому, включая новые пути.
	for p := range available {
		d.Paths = append(d.Paths, p)
	}
	slices.Sort(d.Paths)
	tree, err := diskTree(ctx, root, base, d.Paths)
	if err != nil {
		return d, err
	}
	renamed, err := gitOut(ctx, root, nil, "diff", "--name-status", "--relative", "-z", "-M", base, tree, "--", ".")
	if err != nil {
		return d, err
	}
	fields := strings.Split(string(renamed), "\x00")
	for len(fields) >= 2 {
		code, p := fields[0], fields[1]
		fields = fields[2:]
		if strings.HasPrefix(code, "R") && len(fields) > 0 {
			q := fields[0]
			fields = fields[1:]
			d.Pairs[p] = q
			d.Pairs[q] = p
		}
	}
	if selected != nil {
		take := map[string]bool{}
		for _, p := range selected {
			if !available[p] {
				return d, errors.New("file selection changed, refresh and retry")
			}
			take[p] = true
			if q := d.Pairs[p]; q != "" {
				take[q] = true
			}
		}
		d.Paths = slices.DeleteFunc(d.Paths, func(p string) bool { return !take[p] })
		tree, err = diskTree(ctx, root, base, d.Paths)
		if err != nil {
			return d, err
		}
	}
	d.Tree = tree
	d.Patch, err = gitOut(ctx, root, nil, "diff", "--binary", "--full-index", "--no-renames", "--no-ext-diff", "--no-textconv", base, tree, "--", ".")
	if err != nil {
		return d, err
	}
	preview, err := gitOut(ctx, root, nil, "diff", "--no-renames", "--relative", "--no-ext-diff", "--no-textconv", base, tree, "--", ".")
	if err != nil {
		return d, err
	}
	d.Diff = string(preview)
	d.Token = treeToken(base, tree)
	return d, nil
}

// treePatch — разница двух деревьев в каталоге root: пути от root, патч для git apply.
func treePatch(ctx context.Context, root, from, to string, paths ...string) (treeDelta, error) {
	d := treeDelta{Tree: to}
	spec := append([]string{"--"}, paths...)
	if len(paths) == 0 {
		spec = []string{"--", "."}
	}
	names, err := gitOut(ctx, root, nil, append([]string{"diff", "--name-only", "-z", "--no-renames", "--relative", from, to}, spec...)...)
	if err != nil {
		return d, err
	}
	for _, p := range strings.Split(string(names), "\x00") {
		if p != "" {
			d.Paths = append(d.Paths, p)
		}
	}
	d.Patch, err = gitOut(ctx, root, nil, append([]string{"diff", "--binary", "--full-index", "--no-renames", "--no-ext-diff", "--no-textconv", from, to}, spec...)...)
	return d, err
}

func applyTreePatch(ctx context.Context, root string, d treeDelta) error {
	if len(d.Patch) == 0 {
		return nil
	}
	if err := checkTreePaths(root, d.Paths); err != nil {
		return err
	}
	for _, args := range [][]string{{"apply", "--check", "--whitespace=nowarn", "-"}, {"apply", "--whitespace=nowarn", "-"}} {
		out, err := gitx.Run(ctx, root, gitx.WorktreeEnv(), d.Patch, args...)
		if err != nil {
			return fmt.Errorf("apply worktree changes: %w (%s)", err, out.Stderr)
		}
	}
	return nil
}
