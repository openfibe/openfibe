package chat

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// FileDiff — правка одного файла действием.
type FileDiff struct {
	Path    string
	Added   int
	Removed int
	Binary  bool
	Patch   string // диф этого файла в формате git
	// Large — диф больше MaxPatch: в Patch только заголовки, строки посчитаны.
	Large bool
}

// ActionDiff — изменение рабочей копии одним действием диалога, для ленты
// (спека «Лента диалога»): снимки до и после действия.
type ActionDiff struct {
	Action  int64
	Message int64  // последнее сообщение диалога в момент действия, как у отката
	ToolID  string // id вызова в ответе модели; "" — откат или применение роя
	Tool    string
	Files   []FileDiff
	// Unavailable — почему дифа нет: снимки убраны сроком хранения или не сняты.
	Unavailable string
}

// ActionDiffs — дифы всех действий диалога id по порядку.
func (s *Service) ActionDiffs(ctx context.Context, id string) ([]ActionDiff, error) {
	// Для ленты нужны лишь сохранённые снимки, даже если копия уже удалена.
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("action diffs: %w", err)
	}
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("action diffs: %w", err)
	}
	acts, err := s.opts.Store.Actions(ctx, id, 0)
	if err != nil {
		return nil, fmt.Errorf("action diffs: %w", err)
	}
	if len(acts) == 0 {
		return nil, nil
	}
	var repo *snapshot.Repo
	var root string
	var ok bool
	out := make([]ActionDiff, 0, len(acts))
	for _, a := range acts {
		path := x.Repo
		if t.ID != "" && a.Message > t.OldMessage {
			path = t.Root
		}
		if path != root {
			root = path
			repo, ok, err = s.shadow(ctx, root)
			if err != nil {
				return nil, fmt.Errorf("action diffs: %w", err)
			}
		}
		d := ActionDiff{Action: a.ID, Message: a.Message, ToolID: a.ToolID, Tool: a.Tool}
		switch {
		case !ok:
			d.Unavailable = "the snapshots of this project were removed"
		case a.After == "":
			d.Unavailable = "the snapshot after the action was not taken"
		default:
			d.Files, d.Unavailable = actionFiles(ctx, repo, a.Before, a.After)
		}
		out = append(out, d)
	}
	return out, nil
}

func actionFiles(ctx context.Context, r *snapshot.Repo, before, after string) ([]FileDiff, string) {
	changes, err := r.Changes(ctx, before, after)
	if err != nil {
		return nil, "the snapshots of this action were removed"
	}
	if len(changes) == 0 {
		return nil, ""
	}
	paths := make([]string, 0, len(changes))
	for _, c := range changes {
		paths = append(paths, c.Path)
	}
	text, err := r.Patch(ctx, before, after, paths)
	if err != nil {
		return nil, "the snapshots of this action were removed"
	}
	return splitPatch(text), ""
}

// splitPatch делит диф git по файлам и считает строки.
func splitPatch(text string) []FileDiff {
	var out []FileDiff
	for _, part := range strings.Split("\n"+text, "\ndiff --git ") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		part = "diff --git " + part
		f := FileDiff{Patch: strings.TrimRight(part, "\n") + "\n"}
		inHunk := false
		for _, line := range strings.Split(part, "\n") {
			switch {
			case strings.HasPrefix(line, "@@"):
				inHunk = true
			case !inHunk && strings.HasPrefix(line, "+++ ") && line != "+++ /dev/null":
				// Имя с пробелом git заканчивает TAB.
				f.Path = strings.TrimSuffix(strings.TrimPrefix(line, "+++ b/"), "\t")
			case !inHunk && strings.HasPrefix(line, "--- ") && f.Path == "" && line != "--- /dev/null":
				f.Path = strings.TrimSuffix(strings.TrimPrefix(line, "--- a/"), "\t")
			case !inHunk && strings.HasPrefix(line, "Binary files "):
				f.Binary = true
			case inHunk && strings.HasPrefix(line, "+"):
				f.Added++
			case inHunk && strings.HasPrefix(line, "-"):
				f.Removed++
			}
		}
		if f.Path == "" {
			// Двоичный файл и смена режима: путь — из заголовка.
			head := strings.SplitN(strings.TrimPrefix(part, "diff --git "), "\n", 2)[0]
			if i := strings.Index(head, " b/"); i >= 0 {
				f.Path = head[i+3:]
			}
		}
		out = append(out, f)
	}
	return out
}

const (
	// MaxPatch — больший диф файла показывается без строк.
	MaxPatch = 1 << 20
	// MaxChangeFiles — файлов в списке изменений, остальные посчитаны.
	MaxChangeFiles = 1000
	binarySniff    = 8000
)

// Changes — изменения для экрана «Изменения» (спека «Просмотр изменений»), по путям.
type Changes struct {
	Files   []FileDiff
	Omitted int // файлы сверх MaxChangeFiles
	// Unavailable — почему изменений не показать: не репозиторий, снимки убраны.
	Unavailable string
}

// SessionChanges — чистые изменения диалога id: файлы, которые его действия
// изменили, от состояния перед первым их изменением до текущего. Файл, вернувшийся
// к прежнему содержимому, не входит.
func (s *Service) SessionChanges(ctx context.Context, id string) (Changes, error) {
	x, err := s.execution(ctx, id, 0, 0)
	if err != nil {
		if x.ID != "" && ctx.Err() == nil {
			return Changes{Unavailable: err.Error()}, nil
		}
		return Changes{}, fmt.Errorf("chat changes: %w", err)
	}
	acts, err := s.currentActions(ctx, id)
	if err != nil || len(acts) == 0 {
		if err != nil {
			err = fmt.Errorf("chat changes: %w", err)
		}
		return Changes{}, err
	}
	repo, ok, err := s.shadow(ctx, x.Repo)
	if err != nil {
		return Changes{}, fmt.Errorf("chat changes: %w", err)
	}
	if !ok {
		return Changes{Unavailable: "the snapshots of this chat were removed"}, nil
	}
	// Под замком: уборка снимков не удалит деревья, собранные для показа.
	release, err := s.copyLock(ctx, x.Repo)
	if err != nil {
		return Changes{}, fmt.Errorf("chat changes: %w", err)
	}
	defer release()
	p, err := s.planRevert(ctx, repo, id, 0, "")
	if err != nil {
		return Changes{}, fmt.Errorf("chat changes: %w", err)
	}
	if p.unavailable != "" {
		return Changes{Unavailable: s.snapshotsGone()}, nil
	}
	if len(p.files) == 0 {
		return Changes{}, nil
	}
	before := make(map[string]snapshot.Entry, len(p.files))
	paths := make([]string, 0, len(p.files))
	for _, f := range p.files {
		before[f.Path] = f.Target
		paths = append(paths, f.Path)
	}
	tree, err := repo.Compose(ctx, p.cur.Tree, before)
	if err != nil {
		return Changes{}, fmt.Errorf("chat changes: %w", err)
	}
	text, err := repo.Patch(ctx, tree, p.cur.Tree, paths)
	if err != nil {
		return Changes{}, fmt.Errorf("chat changes: %w", err)
	}
	return limitChanges(splitPatch(text)), nil
}

// WorkingChanges — незакоммиченные изменения проекта repo: отслеживаемые файлы
// против HEAD и новые неигнорируемые. Git пользователя только читается: индекс
// не обновляется.
func (s *Service) WorkingChanges(ctx context.Context, repo string) (Changes, error) {
	git := func(stdin []byte, args ...string) ([]byte, error) {
		res, err := gitx.Run(ctx, repo, gitx.WorktreeEnv(), stdin, append([]string{"-c", "core.quotePath=false"}, args...)...)
		if err != nil {
			return nil, fmt.Errorf("git %s: %w: %s", args[0], err, bytes.TrimSpace(res.Stderr))
		}
		return res.Stdout, nil
	}
	if out, err := git(nil, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(string(out)) != "true" {
		if ctx.Err() != nil {
			return Changes{}, ctx.Err()
		}
		if errors.Is(err, gitx.ErrNotInstalled) {
			return Changes{Unavailable: "git is not installed"}, nil
		}
		return Changes{Unavailable: "the project is not a git repository"}, nil
	}
	base := "HEAD"
	if _, err := git(nil, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		// Коммитов нет: всё отслеживаемое сравнивается с пустым деревом.
		out, err := git([]byte{}, "hash-object", "-t", "tree", "--stdin")
		if err != nil {
			return Changes{}, fmt.Errorf("working changes: %w", err)
		}
		base = strings.TrimSpace(string(out))
	}
	// diff-index, а не diff: git diff обновляет данные файлов в индексе и с --no-optional-locks.
	text, err := git(nil, "diff-index", "-p", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--relative", base, "--", ".")
	if err != nil {
		return Changes{}, fmt.Errorf("working changes: %w", err)
	}
	files := splitPatch(string(text))
	out, err := git(nil, "ls-files", "-z", "-o", "--exclude-standard", "--", ".")
	if err != nil {
		return Changes{}, fmt.Errorf("working changes: %w", err)
	}
	for _, p := range strings.Split(string(out), "\x00") {
		if p == "" || strings.HasSuffix(p, "/") {
			continue // вложенный репозиторий git называет каталогом
		}
		f, err := newFileDiff(repo, p)
		if err != nil {
			return Changes{}, fmt.Errorf("working changes: %w", err)
		}
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b FileDiff) int { return strings.Compare(a.Path, b.Path) })
	return limitChanges(files), nil
}

// newFileDiff — диф нового файла, как его напечатал бы git.
func newFileDiff(repo, rel string) (FileDiff, error) {
	full := filepath.Join(repo, filepath.FromSlash(rel))
	st, err := os.Lstat(full)
	if errors.Is(err, os.ErrNotExist) {
		return FileDiff{Path: rel}, nil // удалён, пока шёл список
	}
	if err != nil {
		return FileDiff{}, err
	}
	mode := "100644"
	var data []byte
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		mode = "120000"
		target, err := os.Readlink(full)
		if err != nil {
			return FileDiff{}, err
		}
		data = []byte(target)
	case !st.Mode().IsRegular():
		return FileDiff{Path: rel, Binary: true, Patch: "diff --git a/" + rel + " b/" + rel + "\n"}, nil
	default:
		if st.Mode()&0o111 != 0 {
			mode = "100755"
		}
		fh, err := os.Open(full)
		if err != nil {
			return FileDiff{}, err
		}
		data, err = io.ReadAll(io.LimitReader(fh, MaxPatch+1))
		_ = fh.Close()
		if err != nil {
			return FileDiff{}, err
		}
	}
	head := fmt.Sprintf("diff --git a/%s b/%s\nnew file mode %s\n", rel, rel, mode)
	f := FileDiff{Path: rel}
	if bytes.IndexByte(data[:min(len(data), binarySniff)], 0) >= 0 {
		f.Binary = true
		f.Patch = head + fmt.Sprintf("Binary files /dev/null and b/%s differ\n", rel)
		return f, nil
	}
	if len(data) > MaxPatch {
		f.Large = true
		f.Patch = head
		return f, nil
	}
	if len(data) == 0 {
		f.Patch = head
		return f, nil
	}
	text := string(data)
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var b strings.Builder
	b.WriteString(head)
	fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n@@ -0,0 +1", rel)
	if len(lines) != 1 {
		fmt.Fprintf(&b, ",%d", len(lines))
	}
	b.WriteString(" @@\n")
	for _, l := range lines {
		b.WriteString("+")
		b.WriteString(l)
	}
	if !strings.HasSuffix(text, "\n") {
		b.WriteString("\n\\ No newline at end of file\n")
	}
	f.Added = len(lines)
	f.Patch = b.String()
	if !utf8.ValidString(f.Patch) {
		f.Patch = strings.ToValidUTF8(f.Patch, "\uFFFD")
	}
	return f, nil
}

// limitChanges обрезает список до MaxChangeFiles и большие дифы до заголовков.
func limitChanges(files []FileDiff) Changes {
	c := Changes{Files: files}
	if len(files) > MaxChangeFiles {
		c.Files, c.Omitted = files[:MaxChangeFiles], len(files)-MaxChangeFiles
	}
	for i, f := range c.Files {
		if len(f.Patch) > MaxPatch {
			head := f.Patch
			if j := strings.Index(head, "\n@@"); j >= 0 {
				head = head[:j+1]
			}
			c.Files[i].Patch, c.Files[i].Large = head, true
		}
	}
	return c
}
