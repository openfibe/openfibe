package chat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

type archiveFile struct {
	Mode fs.FileMode
	Body string
}

func archiveFiles(root string) (map[string]archiveFile, error) {
	out := map[string]archiveFile{}
	err := fs.WalkDir(os.DirFS(root), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() || protectedStepPath(name) {
			return fmt.Errorf("unexpected file in archive: %q", name)
		}
		raw, e := os.ReadFile(filepath.Join(root, name))
		if e != nil {
			return e
		}
		out[name] = archiveFile{info.Mode() & 0100, string(raw)}
		return nil
	})
	return out, err
}

func synchronizeArchive(dir, change string, scope archiveScope, run cliRunner) (map[string]archiveFile, error) {
	before, err := archiveFiles(dir)
	if err != nil {
		return nil, err
	}
	if _, err = strictIssues(run, change, "change", ""); err != nil {
		return nil, err
	}
	baseline := map[string]map[string]int{}
	expected := maps.Clone(before)
	for name, file := range before {
		if strings.HasPrefix(name, scope.To) {
			return nil, errors.New("archive already exists")
		}
		if strings.HasPrefix(name, scope.From) {
			delete(expected, name)
			expected[scope.To+strings.TrimPrefix(name, scope.From)] = file
		}
	}
	for _, name := range scope.Specs {
		if old, ok := before[name]; ok {
			baseline[name], err = strictIssues(run, path.Base(path.Dir(name)), "spec", old.Body)
			if err != nil {
				return nil, err
			}
		}
	}
	if _, err = run("archive", change, "--yes", "--json"); err != nil {
		return nil, err
	}
	after, err := archiveFiles(dir)
	if err != nil {
		return nil, err
	}
	for _, name := range scope.Specs {
		file, ok := after[name]
		old, exists := before[name]
		if !ok || file.Body == "" || exists && old.Mode != file.Mode || !exists && file.Mode&0111 != 0 {
			return nil, fmt.Errorf("verify synchronized specification %s", name)
		}
		issues, e := strictIssues(run, path.Base(path.Dir(name)), "spec", file.Body)
		if e != nil {
			return nil, e
		}
		for issue, count := range issues {
			if count > baseline[name][issue] {
				return nil, fmt.Errorf("resolve new validation warning in %s", name)
			}
		}
		expected[name] = file
	}
	if !maps.Equal(expected, after) {
		return nil, errors.New("OpenSpec changed files outside the expected archive or modified a moved document")
	}
	return after, nil
}

// Изолированный индекс начинается с проверенного коммита. Рабочая копия
// диалога остаётся нетронутой вплоть до перемотки на готовый коммит.
func buildArchive(ctx context.Context, t history.Tree, f history.Follow, scope archiveScope, dir string, run cliRunner) (string, string, error) {
	root := filepath.Join(dir, "project")
	if err := os.Mkdir(root, 0700); err != nil {
		return "", "", err
	}
	env := append(gitx.WorktreeEnv(), "GIT_INDEX_FILE="+filepath.Join(dir, "index"))
	git := func(input []byte, args ...string) (string, error) {
		out, e := gitx.Run(ctx, t.Path, env, input, args...)
		if e != nil {
			return "", fmt.Errorf("prepare archive %s: %w (%s)", args[0], e, out.Stderr)
		}
		return strings.TrimSuffix(string(out.Stdout), "\n"), nil
	}
	prefix, err := filepath.Rel(t.Path, t.Root)
	if err != nil || !filepath.IsLocal(prefix) {
		return "", "", errors.New("check project folder")
	}
	if prefix == "." {
		prefix = ""
	} else {
		prefix = filepath.ToSlash(prefix) + "/"
	}
	if _, err = git(nil, "read-tree", f.Head); err != nil {
		return "", "", err
	}
	names, err := git(nil, "ls-files", "-z", "--", prefix+"openspec")
	if err != nil {
		return "", "", err
	}
	if _, err = git([]byte(names), "checkout-index", "--prefix="+root+"/", "-z", "--stdin"); err != nil {
		return "", "", err
	}
	if _, err = git(nil, "--work-tree="+root, "diff", "--exit-code", "--no-ext-diff", "--no-textconv", "--", prefix+"openspec"); err != nil {
		return "", "", err
	}
	project := filepath.Join(root, prefix)
	after, err := synchronizeArchive(project, f.Change, scope, run)
	if err != nil {
		return "", "", err
	}
	var index bytes.Buffer
	for _, name := range scope.Paths {
		file, exists := after[name]
		if !exists {
			if !strings.HasPrefix(name, scope.From) {
				return "", "", fmt.Errorf("missing archive output %s", name)
			}
			fmt.Fprintf(&index, "0 %s\t%s%s%c", strings.Repeat("0", len(f.Head)), prefix, name, 0)
			continue
		}
		oid, e := git([]byte(file.Body), "hash-object", "-w", "--stdin")
		if e != nil {
			return "", "", e
		}
		mode := "100644"
		if file.Mode&0111 != 0 {
			mode = "100755"
		}
		fmt.Fprintf(&index, "%s %s\t%s%s%c", mode, oid, prefix, name, 0)
	}
	if _, err = git(index.Bytes(), "update-index", "-z", "--index-info"); err != nil {
		return "", "", err
	}
	tree, err := git(nil, "write-tree")
	if err != nil {
		return "", "", err
	}
	commit, err := git(nil, "-c", "user.name=OpenFibe", "-c", "user.email=openfibe@localhost", "commit-tree", tree, "-p", f.Head, "-m", "Archive "+f.Change)
	return tree, commit, err
}

func cleanHead(ctx context.Context, root, branch, head string) error {
	x, err := gitx.InspectCheckout(ctx, root)
	if err != nil {
		return err
	}
	if x.Head != head || x.Branch != branch {
		return fmt.Errorf("open %s at %s and refresh", branch, head)
	}
	if err = gitx.CheckRecoveryIndex(ctx, x.Top); err != nil {
		return err
	}
	dirty, err := taskGitNames(ctx, x.Top, "status", "--porcelain", "-z", "--no-renames", "-uall")
	if err != nil {
		return err
	}
	if len(dirty) > 0 {
		return fmt.Errorf("resolve local changes: %s", strings.Join(dirty, ", "))
	}
	return nil
}

func forwardArchive(ctx context.Context, root, branch, head, target string) error {
	if err := cleanHead(ctx, root, branch, head); err != nil {
		return err
	}
	ok, err := gitx.NewRepo(root).IsMerged(ctx, head, target)
	if err != nil || !ok {
		return errors.Join(err, errors.New("fast-forward unavailable"))
	}
	changed, err := taskGitNames(ctx, root, "diff", "--name-only", "--no-renames", "-z", head, target, "--")
	if err != nil {
		return err
	}
	ignored, err := taskGitNames(ctx, root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return err
	}
	for _, name := range ignored {
		if slices.ContainsFunc(changed, func(p string) bool {
			return p == name || strings.HasPrefix(name, p+"/") || strings.HasPrefix(p, name+"/")
		}) {
			return fmt.Errorf("move ignored file %s before merging", name)
		}
	}
	// Обход игнорируемых файлов может занять время. Повторяем проверку у самой перемотки.
	if err := cleanHead(ctx, root, branch, head); err != nil {
		return err
	}
	if _, err = gitOut(ctx, root, nil, "merge", "--ff-only", "--no-overwrite-ignore", "--no-autostash", target); err != nil {
		return fmt.Errorf("fast-forward %s: %w", branch, err)
	}
	return cleanHead(ctx, root, branch, target)
}
