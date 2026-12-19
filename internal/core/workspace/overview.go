package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Service — сборка типизированного обзора проекта из узких зависимостей.
type Service struct {
	git      Git
	sessions Sessions
	runs     Runs
	turns    ActiveTurns
	now      func() time.Time
}

// New создаёт Service; now задаёт «сейчас» (для позднейших изменений).
func New(git Git, sessions Sessions, runs Runs, turns ActiveTurns, now func() time.Time) *Service {
	return &Service{git: git, sessions: sessions, runs: runs, turns: turns, now: now}
}

// normalize — единая нормализация пути: EvalSymlinks, затем Clean; при
// ошибке раскрытия ссылок — только Clean исходной строки.
func normalize(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(r)
	}
	return filepath.Clean(p)
}

// workingStates — состояния прогонов, занимающие сессию.
var workingStates = map[string]bool{"queued": true, "trying": true, "running": true}

// gitFailed — отказ git_failed с текстом stderr, если сбой типизирован.
func gitFailed(cause error) error {
	ref := &Refusal{Kind: RefusalGitFailed, Err: cause}
	var ge *gitx.GitError
	if errors.As(cause, &ge) {
		ref.GitStderr = ge.Stderr
	}
	return ref
}

// Overview строит типизированную сводку каталога dir.
func (s *Service) Overview(ctx context.Context, dir string) (Overview, error) {
	inside, bare, top, err := s.git.Inside(ctx, dir)
	if err != nil {
		return Overview{}, err
	}
	if !inside {
		return Overview{Availability: OutsideGit}, nil
	}
	if bare {
		return Overview{Availability: UnsupportedBare}, nil
	}
	entries, err := s.git.Worktrees(ctx, dir)
	if err != nil {
		return Overview{}, gitFailed(err)
	}
	if len(entries) > 0 && entries[0].Bare {
		return Overview{Availability: UnsupportedBare}, nil
	}
	head, err := s.git.HeadState(ctx, dir)
	if err != nil {
		return Overview{}, gitFailed(err)
	}
	branches, err := s.git.LocalBranches(ctx, dir)
	if err != nil {
		return Overview{}, gitFailed(err)
	}
	root := normalize(top)
	if head.Unborn {
		// Нерождённый HEAD: без веток и ворктри; битый HEAD — ошибка выше.
		return Overview{Availability: Unborn, Root: root, Head: head}, nil
	}

	sessions, err := s.sessions.ListSessions(ctx)
	if err != nil {
		return Overview{}, fmt.Errorf("list sessions: %w", err)
	}
	runList, err := s.runs.ListRuns(ctx)
	if err != nil {
		return Overview{}, fmt.Errorf("list runs: %w", err)
	}
	active := s.turns.ActiveSessions()

	wts := make([]Worktree, 0, len(entries))
	for _, e := range entries {
		wts = append(wts, s.buildWorktree(ctx, e, root, sessions, runList, active))
	}
	// Порядок: текущая, затем основная, затем прочие по пути.
	sort.SliceStable(wts, func(i, j int) bool {
		ri, rj := wtRank(wts[i]), wtRank(wts[j])
		if ri != rj {
			return ri < rj
		}
		return ri != 2 || wts[i].Path < wts[j].Path
	})

	curBranch := ""
	for _, w := range wts {
		if w.Current {
			curBranch = w.Branch
			break
		}
	}
	out := make([]Branch, 0, len(branches))
	for _, b := range branches {
		br := Branch{Name: b.Name, SHA: b.SHA, Current: b.Name == curBranch}
		for _, w := range wts {
			if w.Current || w.Branch != b.Name {
				continue
			}
			br.WorktreePath = w.Path
			br.WorktreeMissing = w.Missing
			break
		}
		out = append(out, br)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })

	return Overview{
		Availability: Available,
		Root:         root,
		Head:         head,
		Branches:     out,
		Worktrees:    wts,
	}, nil
}

// wtRank — приоритет места ворктри: текущая, основная, прочие.
func wtRank(w Worktree) int {
	switch {
	case w.Current:
		return 0
	case w.Main:
		return 1
	default:
		return 2
	}
}

// buildWorktree заполняет одну рабочую копию: сессии, активность, занятость.
func (s *Service) buildWorktree(ctx context.Context, e gitx.WorktreeEntry, root string,
	sessions []Session, runList []Run, active []string) Worktree {
	path := normalize(e.Path)
	w := Worktree{
		Path:         path,
		Main:         e.Main,
		Current:      path == root,
		Branch:       e.Branch,
		Detached:     e.Detached,
		HEAD:         e.HEAD,
		Locked:       e.Locked,
		ChangesKnown: false,
	}
	dirExists := true
	if _, serr := os.Stat(path); serr != nil {
		dirExists = false
	}
	w.Missing = e.Prunable && !dirExists
	w.Broken = e.Prunable && dirExists

	// Сессии ворктри: Repo совпадает с путём ворктри (подкаталог — не он).
	var own []Session
	for _, sess := range sessions {
		if normalize(sess.Repo) == path {
			own = append(own, sess)
		}
	}
	slices.SortFunc(own, func(a, b Session) int { return strings.Compare(a.ID, b.ID) })
	ids := make(map[string]bool, len(own))
	for _, sess := range own {
		ids[sess.ID] = true
		w.Sessions = append(w.Sessions, sess.ID)
	}

	activity := time.Time{}
	for _, sess := range own {
		if sess.UpdatedAt.After(activity) {
			activity = sess.UpdatedAt
		}
	}
	if !w.Missing && !w.Broken {
		if st, err := s.git.HeadState(ctx, path); err == nil {
			w.ChangesKnown = true
			w.Changes, w.Tracked = st.Changes, st.Tracked
		}
		if t, err := s.git.CommitTime(ctx, path, "HEAD"); err == nil && t.After(activity) {
			activity = t
		}
	}
	if t, ok, err := s.git.RegisteredAt(ctx, path); err == nil && ok && t.After(activity) {
		activity = t
	}
	w.Activity = activity

	w.Busy = busy(own, runList, ids, active)
	return w
}

// busy: ход агента важнее прогонов, прогон — сессий; минимальный ID прогона.
func busy(own []Session, runList []Run, ids map[string]bool, active []string) Busy {
	for _, id := range active {
		if ids[id] {
			return Busy{Kind: BusyWorking, By: "turn"}
		}
	}
	lowest := int64(0)
	for _, r := range runList {
		if !ids[r.SessionID] || !workingStates[r.State] {
			continue
		}
		if lowest == 0 || r.ID < lowest {
			lowest = r.ID
		}
	}
	if lowest != 0 {
		return Busy{Kind: BusyWorking, By: "run", RunID: lowest}
	}
	if len(own) > 0 {
		return Busy{Kind: BusyOpen}
	}
	return Busy{Kind: BusyFree}
}
