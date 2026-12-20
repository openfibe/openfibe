package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Service — сборка типизированного обзора проекта из узких зависимостей.
type Service struct {
	git       Git
	sessions  Sessions
	runs      Runs
	turns     ActiveTurns
	now       func() time.Time
	inspector Inspector
	branchOps BranchOps
	copyLocks CopyLocks
	worktrees WorktreeOps
	removeOps RemoveOps
	prune     PruneOps
}

// New создаёт Service; now задаёт «сейчас» для признаков устаревания.
func New(git Git, sessions Sessions, runs Runs, turns ActiveTurns, now func() time.Time) *Service {
	return &Service{git: git, sessions: sessions, runs: runs, turns: turns, now: now}
}

// WithInspector задаёт необязательный Inspector; nil — без инспектора;
// возвращает s.
func (s *Service) WithInspector(i Inspector) *Service {
	s.inspector = i
	return s
}

// normalize — единая нормализация пути: EvalSymlinks, затем Clean; при
// ошибке раскрытия ссылок — только Clean исходной строки.
func normalize(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(r)
	}
	return filepath.Clean(p)
}

// isWorking — состояние прогона занимает сессию (queued, trying, running).
func isWorking(state string) bool {
	switch history.RunState(state) {
	case history.RunQueued, history.RunTrying, history.RunRunning:
		return true
	}
	return false
}

// isFinished — прогон достоверно завершён (finished, failed, interrupted):
// только после этого роевая копия устаревает и может быть удалена; любое
// иное, в том числе незнакомое, состояние защищает копию.
func isFinished(state string) bool {
	switch history.RunState(state) {
	case history.RunFinished, history.RunFailed, history.RunInterrupted:
		return true
	}
	return false
}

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
		return Overview{}, gitFailed(err)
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

	// База для причины merged: один DetectBase на обзор; сбой — без причины.
	var base gitx.BaseBranch
	baseFound := false
	if s.inspector != nil {
		if b, ok, bErr := s.inspector.DetectBase(ctx, dir); bErr == nil {
			base, baseFound = b, ok
		}
	}

	wts := make([]Worktree, 0, len(entries))
	for _, e := range entries {
		wts = append(wts, s.buildWorktree(ctx, e, root, sessions, runList, active, dir))
	}
	// Роевые копии уезжают в группу Swarm; список Worktrees — только обычные.
	ownerOf := swarmOwners(wts)
	plain := make([]Worktree, 0, len(entries))
	swarm := make([]Worktree, 0)
	for _, w := range wts {
		if owner, ok := ownerOf[w.Path]; ok {
			linkSwarm(&w, owner, sessions, runList)
			swarm = append(swarm, w)
			continue
		}
		plain = append(plain, w)
	}
	// Порядок: текущая, затем основная, затем прочие по пути.
	sort.SliceStable(plain, func(i, j int) bool {
		ri, rj := wtRank(plain[i]), wtRank(plain[j])
		if ri != rj {
			return ri < rj
		}
		return ri != 2 || plain[i].Path < plain[j].Path
	})
	sort.Slice(swarm, func(i, j int) bool { return swarm[i].Path < swarm[j].Path })
	for i := range plain {
		s.fillStale(ctx, &plain[i], base, baseFound)
	}
	for i := range swarm {
		s.fillStale(ctx, &swarm[i], base, baseFound)
	}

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

	baseName := ""
	if baseFound {
		baseName = base.Name
	}
	return Overview{
		Availability: Available,
		Root:         root,
		Head:         head,
		Branches:     out,
		Worktrees:    plain,
		Swarm:        swarm,
		Base:         baseName,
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

// buildWorktree заполняет одну рабочую копию: сессии, активность, занятость
// и идентификатор регистрации; dir — каталог обзора, из которого инспектор
// ищет регистрацию (git внутри отсутствующего каталога копии не запускаем).
func (s *Service) buildWorktree(ctx context.Context, e gitx.WorktreeEntry, root string,
	sessions []Session, runList []Run, active []string, dir string) Worktree {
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
		if t, ok, err := s.git.RegisteredAt(ctx, path); err == nil && ok && t.After(activity) {
			activity = t
		}
	}
	// Регистрация копии: id — всем неосновным; отсутствующим и битым копиям
	// время регистрации берём из Registration вместо RegisteredAt.
	if s.inspector != nil && !w.Main {
		if id, at, ok, _ := s.inspector.Registration(ctx, dir, path); ok {
			w.ID = id
			if (w.Missing || w.Broken) && at.After(activity) {
				activity = at
			}
		}
	}
	w.Activity = activity

	w.Busy = busy(own, runList, ids, active)
	return w
}

// swarmOwners — карта «роевая копия → корень-владелец»: роевой считается
// копия, родительский каталог которой равен <путь копии-владельца>/.fibe/wt.
func swarmOwners(wts []Worktree) map[string]string {
	owner := map[string]string{}
	for _, w := range wts {
		parent := filepath.Dir(w.Path)
		for _, o := range wts {
			if o.Path == w.Path {
				continue
			}
			if parent == filepath.Join(o.Path, ".fibe", "wt") {
				owner[w.Path] = o.Path
				break
			}
		}
	}
	return owner
}

// tryRunPattern — шаблон каталога пробы инструментов для прогона runID:
// ^t-try-ГГГГГГГГ-ЧЧММСС-r<RunID>-.
func tryRunPattern(runID int64) *regexp.Regexp {
	return regexp.MustCompile(`^t-try-[0-9]{8}-[0-9]{6}-r` + strconv.FormatInt(runID, 10) + `-`)
}

// linkSwarm привязывает роевую копию к прогону: прогон подходит, когда его
// сессия сидит в корне-владельце и имя каталога начинается с «<TaskID>-» или
// совпадает с шаблоном пробы для этого прогона; ровно один — Linked, ни
// одного — no_record, несколько — ambiguous; занятый прогон держит Busy.
func linkSwarm(w *Worktree, owner string, sessions []Session, runList []Run) {
	repoOf := make(map[string]string, len(sessions))
	for _, sess := range sessions {
		repoOf[sess.ID] = normalize(sess.Repo)
	}
	name := filepath.Base(w.Path)
	matched := make([]Run, 0, 2)
	var try bool
	for _, r := range runList {
		if repoOf[r.SessionID] != owner {
			continue
		}
		byTry := tryRunPattern(r.ID).MatchString(name)
		if (r.TaskID != "" && strings.HasPrefix(name, r.TaskID+"-")) || byTry {
			matched = append(matched, r)
			try = try || byTry
		}
	}
	link := SwarmLink{Protected: true}
	switch {
	case len(matched) == 1:
		link.Linked = true
		link.RunID = matched[0].ID
		link.State = matched[0].State
		link.Try = try
		// Защита снята только для не-пробы в завершённом состоянии.
		link.Protected = try || !isFinished(link.State)
		if isWorking(link.State) {
			w.Busy = Busy{Kind: BusyWorking, By: "run", RunID: link.RunID}
		}
	case len(matched) > 1:
		link.Reason = "ambiguous"
	default:
		link.Reason = "no_record"
	}
	w.Swarm = &link
}

// fillStale — первая подходящая причина устаревания: отсутствующая копия,
// завершённый прогон роя, влитый HEAD и долгое бездействие; основная копия и
// занятая (working) — никогда. Обзор ничего не пишет: результат повторного
// обзора совпадает.
func (s *Service) fillStale(ctx context.Context, w *Worktree, base gitx.BaseBranch, baseFound bool) {
	if w.Main || w.Busy.Kind == BusyWorking {
		return
	}
	if w.Missing {
		w.Stale = &Stale{Kind: StaleMissing}
		return
	}
	if w.Swarm != nil && w.Swarm.Linked && isFinished(w.Swarm.State) {
		w.Stale = &Stale{Kind: StaleSwarmRunNotActive, RunID: w.Swarm.RunID}
		return
	}
	now := s.now()
	if s.inspector != nil && baseFound && !w.Broken && w.HEAD != "" &&
		(w.Detached || w.Branch != base.Short) &&
		now.Sub(w.Activity) >= 24*time.Hour {
		if merged, mErr := s.inspector.IsMerged(ctx, w.Path, w.HEAD, base.Ref); mErr == nil && merged {
			w.Stale = &Stale{Kind: StaleMerged, Base: base.Name}
			return
		}
	}
	// Неизвестная активность (все источники не ответили) — не «давно без дела».
	if len(w.Sessions) == 0 && !w.Activity.IsZero() && now.Sub(w.Activity) > 14*24*time.Hour {
		w.Stale = &Stale{Kind: StaleNoActivity, Days: int(now.Sub(w.Activity) / (24 * time.Hour))}
	}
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
		if !ids[r.SessionID] || !isWorking(r.State) {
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
