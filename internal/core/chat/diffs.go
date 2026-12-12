package chat

import (
	"context"
	"fmt"
	"strings"

	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// FileDiff — правка одного файла действием.
type FileDiff struct {
	Path    string
	Added   int
	Removed int
	Binary  bool
	Patch   string // диф этого файла в формате git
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
	x, err := s.opts.Store.Session(ctx, id)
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
	repo, ok, err := s.shadow(ctx, x.Repo)
	if err != nil {
		return nil, fmt.Errorf("action diffs: %w", err)
	}
	out := make([]ActionDiff, 0, len(acts))
	for _, a := range acts {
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
