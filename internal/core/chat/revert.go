package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/snapshot"
	"github.com/openfibe/openfibe/internal/core/store"
	"github.com/openfibe/openfibe/internal/core/tooldiag"
)

// ErrBusy — идёт ход: откат недоступен до остановки.
var ErrBusy = errors.New("the chat is running a turn: stop it first")

var (
	errRevertUnfinished = errors.New("the previous revert is unfinished: retry or undo it first")
	errNothingToRetry   = errors.New("there is no unfinished revert")
	errNothingToUndo    = errors.New("there is no revert to undo")
)

// RevertPreview — что вернёт откат к сообщению: пути с их состоянием и диф к целям.
type RevertPreview struct {
	Message     int64
	Files       []snapshot.PathPlan
	Patch       string
	HeadMoved   bool   // HEAD сменился с выбранного места: коммиты останутся
	Unavailable string // откат файлов недоступен: причина
}

// FailedPath — путь, который записать не удалось.
type FailedPath struct {
	Path  string
	Error string
}

// RevertResult — итог отката или его отмены.
type RevertResult struct {
	Revert  history.Revert
	Written []string     // возвращены
	Kept    []string     // оставлены: их изменил не только этот диалог или после показа
	Failed  []FailedPath // записать не удалось
}

func keepRef(session string) string { return "refs/fibe/" + session }

// snapshots — теневой репозиторий проекта, один на проект.
func (s *Service) snapshots(ctx context.Context, repo string) (*snapshot.Repo, error) {
	s.mu.Lock()
	r := s.snaps[repo]
	s.mu.Unlock()
	if r != nil {
		return r, nil
	}
	root, err := s.snapshotRoot()
	if err != nil {
		return nil, err
	}
	r, err = snapshot.OpenDiag(ctx, root, repo, s.opts.ToolDiag)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev := s.snaps[repo]; prev != nil {
		return prev, nil
	}
	s.snaps[repo] = r
	return r, nil
}

func (s *Service) snapshotRoot() (string, error) {
	if s.opts.SnapshotRoot != "" {
		return s.opts.SnapshotRoot, nil
	}
	return snapshot.DefaultRoot()
}

// copyLock берёт замок рабочей копии: ни один диалог проекта её не меняет.
func (s *Service) copyLock(ctx context.Context, repo string) (func(), error) {
	s.mu.Lock()
	if s.copies[repo] == nil {
		s.copies[repo] = make(chan struct{}, 1)
	}
	ch := s.copies[repo]
	s.mu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// LockCopy берёт замок записи рабочей копии root, как ходы перед правками.
func (s *Service) LockCopy(ctx context.Context, root string) (func(), error) {
	key, err := store.RepoKey(root)
	if err != nil {
		return nil, fmt.Errorf("lock working copy: %w", err)
	}
	return s.copyLock(ctx, key)
}

// userHead — HEAD пользователя; "" — не репозиторий или коммитов нет.
func userHead(ctx context.Context, repo string) string {
	res, err := gitx.Run(ctx, repo, gitx.WorktreeEnv(), nil, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

// change — обёртка действия, способного изменить копию: снимки до и после (design §7.2).
func (r *turnRun) change(ctx context.Context, path string, do func() tools.Result) tools.Result {
	var force []string
	if path != "" {
		force = []string{path}
	}
	return r.changePaths(ctx, force, func(*snapshot.Repo, string) tools.Result {
		if g := r.model.recoveryGuard; g != nil {
			if err := r.s.verifyRecovery(ctx, r.d.id, g); err != nil {
				return r.blockRecovery(err)
			}
		}
		// Изменение начинается только после разрешения команды и снимка для отката.
		if err := r.guardWrite(ctx, path); err != nil {
			return followError(err)
		}
		res := do()
		if !res.IsError && r.model.recoveryGuard != nil {
			if err := r.recordRecoveryEdit(context.WithoutCancel(ctx), path); err != nil {
				return r.blockRecovery(err)
			}
		}
		return res
	})
}

func (r *turnRun) blockRecovery(err error) tools.Result {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return followError(errors.Join(err, r.s.pauseFollow(r.d, "recovery_blocked", err.Error())))
}
func (r *turnRun) changePaths(ctx context.Context, force []string, do func(*snapshot.Repo, string) tools.Result) tools.Result {
	keep := keepRef(r.d.id)
	repo, err := r.s.snapshots(ctx, r.model.repo)
	var before snapshot.Snapshot
	if err == nil {
		before, err = repo.Take(ctx, keep, force)
	}
	if err != nil {
		text := fmt.Sprintf("snapshot before the action failed, the action was not run: %v", err)
		r.notice(text)
		return tools.Result{Content: text, IsError: true}
	}
	head := userHead(ctx, r.model.repo)
	endAction := tooldiag.Begin(ctx, r.diagSink(), tooldiag.PhaseAction)
	res := do(repo, before.Tree)
	endAction(tooldiag.Status(ctx, res.IsError))
	// Снимок после — и при остановке: команда могла успеть что-то изменить.
	bg := context.WithoutCancel(ctx)
	after, afterErr := repo.TakeAfter(bg, keep, force, before)
	if afterErr == nil && !res.IsError && len(after.Missed) > 0 {
		for _, path := range after.Missed {
			root, wt := repo.NestedRoot(path)
			key := path
			if wt {
				key = root
			}
			r.stateMu.Lock()
			if r.missed[key] {
				r.stateMu.Unlock()
				continue
			}
			if r.missed == nil {
				r.missed = map[string]bool{}
			}
			r.missed[key] = true
			r.stateMu.Unlock()
			if wt {
				r.notice(root + " is an executor's own git worktree: the chat does not track or revert changes there")
				continue
			}
			r.notice(fmt.Sprintf("%s is inside a separate git repository: this change cannot be reverted from the chat", path))
		}
	}
	if afterErr == nil && after.Tree == before.Tree {
		return res
	}
	// Привязка действия — из контекста вызова, а не из полей хода: параллельное
	// чтение не должно подменить сообщение и ToolUseID изменяющего вызова.
	msg, tool, id := r.lastCall()
	if v, ok := callIdentityOf(ctx); ok && v.id != "" {
		msg, tool, id = v.msg, v.name, v.id
	}
	a := history.Action{SessionID: r.d.id, Turn: r.turn, Message: msg, Tool: tool, ToolID: id, Before: before.Tree, After: after.Tree, Head: head}
	if afterErr != nil {
		a.After = ""
	}
	if _, err := r.s.opts.Store.AddAction(bg, a); err != nil {
		r.recordAbort(ctx, fmt.Errorf("record the action for rollback: %w", err))
	} else if afterErr != nil {
		r.recordAbort(ctx, fmt.Errorf("snapshot after the action failed: %w", afterErr))
	}
	return res
}

func (r *turnRun) notice(text string) {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	r.s.emit(r.d, Event{Kind: EventNotice, Notice: text})
}

// revertDialog берёт диалог без хода; d.mu остаётся взятым у вызывающего.
func (s *Service) revertDialog(ctx context.Context, id string) (*dialog, history.Session, []history.Message, error) {
	d, err := s.lock(ctx, id)
	if err != nil {
		return nil, history.Session{}, nil, err
	}
	fail := func(err error) (*dialog, history.Session, []history.Message, error) {
		d.mu.Unlock()
		return nil, history.Session{}, nil, err
	}
	if d.busy() {
		return fail(ErrBusy)
	}
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return fail(err)
	}
	msgs, err := s.opts.Store.Messages(ctx, id)
	if err != nil {
		return fail(err)
	}
	return d, x, msgs, nil
}

// userMessage — своё, не убранное сообщение пользователя id; what — действие для ошибки.
func userMessage(msgs []history.Message, id int64, what string) (history.Message, error) {
	i := slices.IndexFunc(msgs, func(m history.Message) bool { return m.ID == id })
	if i < 0 {
		return history.Message{}, fmt.Errorf("%s message %d: %w", what, id, history.ErrNotFound)
	}
	m := msgs[i]
	if m.Role != "user" || m.RevertedBy != 0 || len(openResults(m.Content)) > 0 {
		return history.Message{}, fmt.Errorf("%s message %d: it is not a user message", what, id)
	}
	return m, nil
}

// live — сообщения, не убранные откатом.
func live(msgs []history.Message) []history.Message {
	return slices.DeleteFunc(slices.Clone(msgs), func(m history.Message) bool { return m.RevertedBy != 0 })
}

// liveCompactions — сжатия, по которым модель видит историю: без убранного откатом
// и без записей об одном расходе.
func liveCompactions(all []history.Compaction) []history.Compaction {
	return slices.DeleteFunc(slices.Clone(all), func(c history.Compaction) bool { return c.RevertedBy != 0 || vain(c) })
}

// withText дописывает к содержимому сообщения пользователя текстовый блок.
func withText(content json.RawMessage, text string) json.RawMessage {
	var blocks []json.RawMessage
	if err := json.Unmarshal(content, &blocks); err != nil {
		return content
	}
	return mustJSON(append(blocks, mustJSON(map[string]string{"type": "text", "text": text})))
}

// revertNote — заметка к следующему сообщению после откатов только файлов: модель
// должна знать, какие файлы стали прежними. Незаконченный откат сообщение не пускает.
func (s *Service) revertNote(ctx context.Context, id string) (string, error) {
	last, ok, err := s.opts.Store.LastRevert(ctx, id)
	if err != nil || !ok {
		return "", err
	}
	if last.State == history.RevertApplying {
		return "", errRevertUnfinished
	}
	done, err := s.opts.Store.DoneReverts(ctx, id)
	if err != nil {
		return "", err
	}
	// Все откаты файлов с прошлого сообщения; состояние пути — по последнему.
	removed := map[string]bool{}
	var paths []string
	for _, r := range done {
		if r.Kind != history.RevertFiles {
			continue
		}
		for _, p := range r.Paths {
			if _, seen := removed[p.Path]; !seen {
				paths = append(paths, p.Path)
			}
			removed[p.Path] = p.Mode == ""
		}
	}
	if len(paths) == 0 {
		return "", nil
	}
	slices.Sort(paths)
	var b strings.Builder
	b.WriteString("<files-restored>\nThe user restored these files to their state before one of their earlier messages in this chat. Read a file again before relying on what you saw of it earlier:\n")
	for _, p := range paths {
		b.WriteString("- " + p)
		if removed[p] {
			b.WriteString(" (removed)")
		}
		b.WriteString("\n")
	}
	b.WriteString("</files-restored>")
	return b.String(), nil
}

// setDraft ставит черновик диалога и рассылает запись; d.mu взят.
func (s *Service) setDraft(ctx context.Context, d *dialog, draft func(old string) string) error {
	x, err := s.opts.Store.Session(ctx, d.id)
	if err != nil {
		return err
	}
	if next := draft(x.Draft); next != x.Draft {
		x.Draft = next
		if err := s.opts.Store.UpdateSession(ctx, x); err != nil {
			return err
		}
		s.emit(d, Event{Kind: EventSession, Session: &x})
	}
	return nil
}

// Fork начинает новый диалог с сообщениями id до message: текст message — в его поле
// ввода, исходный диалог и файлы не меняются.
func (s *Service) Fork(ctx context.Context, id string, message int64) (history.Session, error) {
	d, x, msgs, err := s.revertDialog(ctx, id)
	if err != nil {
		return history.Session{}, err
	}
	defer d.mu.Unlock()
	m, err := userMessage(msgs, message, "fork at")
	if err != nil {
		return history.Session{}, err
	}
	fork, err := s.opts.Store.ForkSession(ctx, id, message, history.Session{
		Repo: x.Repo, Title: x.Title, Model: x.Model, Mode: x.Mode, Permissions: x.Permissions, Slider: x.Slider, Draft: firstText(m.Content)})
	return s.initialTree(ctx, fork, err)
}

// openResults — id вызовов, на которые отвечают блоки tool_result.
func openResults(content []byte) []string {
	raw, err := blocksOf(content)
	if err != nil {
		return nil
	}
	var ids []string
	for _, b := range raw {
		var x block
		if json.Unmarshal(b, &x) == nil && x.Type == "tool_result" {
			ids = append(ids, x.ToolUseID)
		}
	}
	return ids
}

type revertPlan struct {
	acts        []history.Action
	cur         snapshot.Snapshot
	files       []snapshot.PathPlan
	unavailable string
}

// planRevert — план отката действий диалога после сообщения message (design §7.2).
func (s *Service) planRevert(ctx context.Context, repo *snapshot.Repo, sessionID string, message int64, keep string) (revertPlan, error) {
	var p revertPlan
	var err error
	if p.acts, err = s.opts.Store.Actions(ctx, sessionID, message); err != nil {
		return p, err
	}
	if p.cur, err = repo.Take(ctx, keep, nil); err != nil {
		return p, err
	}
	if len(p.acts) == 0 {
		return p, nil
	}
	if ok, err := repo.Has(ctx, p.acts[0].Before); err != nil {
		return p, err
	} else if !ok {
		p.unavailable = s.snapshotsGone() + ": files cannot be reverted"
		return p, nil
	}
	steps := make([]snapshot.Step, 0, len(p.acts))
	var paths []string
	for i, a := range p.acts {
		to, missing := a.After, a.After == ""
		if missing {
			to = p.cur.Tree
			if i+1 < len(p.acts) {
				to = p.acts[i+1].Before
			}
		}
		ch, err := repo.Changes(ctx, a.Before, to)
		if err != nil {
			return p, err
		}
		for _, c := range ch {
			paths = append(paths, c.Path)
		}
		steps = append(steps, snapshot.Step{Changes: ch, AfterMissing: missing})
	}
	slices.Sort(paths)
	current, err := repo.Entries(ctx, p.cur.Tree, slices.Compact(paths))
	if err != nil {
		return p, err
	}
	p.files = snapshot.Plan(steps, current)
	return p, nil
}

// PreviewRevert показывает, что вернёт откат файлов к состоянию перед сообщением message.
func (s *Service) PreviewRevert(ctx context.Context, id string, message int64) (RevertPreview, error) {
	d, x, msgs, err := s.revertDialog(ctx, id)
	if err != nil {
		return RevertPreview{}, err
	}
	defer d.mu.Unlock()
	if _, err := userMessage(msgs, message, "revert to"); err != nil {
		return RevertPreview{}, err
	}
	// Файлы прежнего поколения или недоступной копии не вернуть, переписку — можно:
	// окно получает причину и предлагает откат только диалога.
	if x, err = s.execution(ctx, id, 0, message); err != nil {
		if ctx.Err() != nil {
			return RevertPreview{}, err
		}
		return RevertPreview{Message: message, Unavailable: err.Error()}, nil
	}
	repo, err := s.snapshots(ctx, x.Repo)
	if err != nil {
		return RevertPreview{}, err
	}
	// Под замком: уборка снимков не удалит деревья, собранные для показа.
	release, err := s.copyLock(ctx, x.Repo)
	if err != nil {
		return RevertPreview{}, err
	}
	defer release()
	p, err := s.planRevert(ctx, repo, id, message, "")
	if err != nil {
		return RevertPreview{}, fmt.Errorf("preview revert: %w", err)
	}
	pre := RevertPreview{Message: message, Files: p.files, Unavailable: p.unavailable}
	if len(p.acts) > 0 && p.acts[0].Head != "" {
		pre.HeadMoved = userHead(ctx, x.Repo) != p.acts[0].Head
	}
	if len(p.files) == 0 {
		return pre, nil
	}
	targets := make(map[string]snapshot.Entry, len(p.files))
	paths := make([]string, 0, len(p.files))
	for _, f := range p.files {
		targets[f.Path] = f.Target
		paths = append(paths, f.Path)
	}
	tree, err := repo.Compose(ctx, p.cur.Tree, targets)
	if err == nil {
		pre.Patch, err = repo.Patch(ctx, p.cur.Tree, tree, paths)
	}
	if err != nil {
		return RevertPreview{}, fmt.Errorf("preview revert: %w", err)
	}
	return pre, nil
}

// Revert откатывает к состоянию перед сообщением message. Пишутся только пути,
// показанные в shown с тем же текущим содержимым: чистые и названные в overwrite.
func (s *Service) Revert(ctx context.Context, id string, message int64, kind history.RevertKind, shown []snapshot.PathPlan, overwrite []string) (RevertResult, error) {
	d, x, msgs, err := s.revertDialog(ctx, id)
	if err != nil {
		return RevertResult{}, err
	}
	defer d.mu.Unlock()
	m, err := userMessage(msgs, message, "revert to")
	if err != nil {
		return RevertResult{}, err
	}
	beforeRevert := func() error {
		d.cancelGate()
		return s.pauseFollow(d, "reverted", "chat reverted, review the copy before resuming")
	}
	// Откат диалога возвращает текст сообщения в поле ввода.
	draftBack := func() error {
		return s.setDraft(ctx, d, func(string) string { return firstText(m.Content) })
	}
	if last, ok, err := s.opts.Store.LastRevert(ctx, id); err != nil {
		return RevertResult{}, err
	} else if ok && last.State == history.RevertApplying {
		return RevertResult{}, errRevertUnfinished
	}
	switch kind {
	case history.RevertAll, history.RevertFiles:
	case history.RevertDialog:
		if err = beforeRevert(); err != nil {
			return RevertResult{}, err
		}
		rev, err := s.opts.Store.AddRevert(ctx, history.Revert{SessionID: id, Message: message, Kind: kind})
		if err == nil {
			err = s.opts.Store.FinishRevert(ctx, rev.ID, "")
		}
		if err == nil {
			err = draftBack()
		}
		if err != nil {
			return RevertResult{}, err
		}
		rev.State = history.RevertDone
		s.emit(d, Event{Kind: EventRevert, Revert: &rev})
		return RevertResult{Revert: rev}, nil
	default:
		return RevertResult{}, fmt.Errorf("revert: unknown kind %q", kind)
	}
	x, err = s.execution(ctx, id, 0, message)
	if err != nil {
		return RevertResult{}, err
	}
	repo, err := s.snapshots(ctx, x.Repo)
	if err != nil {
		return RevertResult{}, err
	}
	release, err := s.copyLock(ctx, x.Repo)
	if err != nil {
		return RevertResult{}, err
	}
	defer release()
	p, err := s.planRevert(ctx, repo, id, message, keepRef(id))
	if err != nil {
		return RevertResult{}, fmt.Errorf("revert: %w", err)
	}
	if p.unavailable != "" {
		return RevertResult{}, errors.New(p.unavailable)
	}
	seen := make(map[string]snapshot.Entry, len(shown))
	for _, f := range shown {
		seen[f.Path] = f.Current
	}
	var res RevertResult
	var writes []snapshot.Write
	var targets []history.RevertPath
	for _, f := range p.files {
		cur, ok := seen[f.Path]
		if !ok || cur != f.Current || f.State != snapshot.Clean && !slices.Contains(overwrite, f.Path) {
			res.Kept = append(res.Kept, f.Path)
			continue
		}
		writes = append(writes, snapshot.Write{Path: f.Path, Entry: f.Target})
		targets = append(targets, history.RevertPath{Path: f.Path, Mode: f.Target.Mode, Blob: f.Target.Blob})
	}
	if err = beforeRevert(); err != nil {
		return RevertResult{}, err
	}
	rev, err := s.opts.Store.AddRevert(ctx, history.Revert{SessionID: id, Message: message, Kind: kind, Before: p.cur.Tree, Paths: targets})
	if err != nil {
		return RevertResult{}, err
	}
	if kind == history.RevertAll {
		if err := draftBack(); err != nil {
			return RevertResult{}, err
		}
	}
	res.Revert = rev
	return s.applyRevert(ctx, d, repo, msgs, p.cur, writes, res, "revert", func(after string) error {
		return s.opts.Store.FinishRevert(ctx, rev.ID, after)
	})
}

// RetryRevert доводит оборвавшийся откат: путь, уже равный цели, возвращён;
// равный снимку перед откатом — пишется; иначе его изменили, и он остаётся.
func (s *Service) RetryRevert(ctx context.Context, id string) (RevertResult, error) {
	d, x, msgs, err := s.revertDialog(ctx, id)
	if err != nil {
		return RevertResult{}, err
	}
	defer d.mu.Unlock()
	last, ok, err := s.opts.Store.LastRevert(ctx, id)
	if err != nil {
		return RevertResult{}, err
	}
	if !ok || last.State != history.RevertApplying {
		return RevertResult{}, errNothingToRetry
	}
	repo, release, cur, before, current, err := s.revertState(ctx, x, last)
	if err != nil {
		return RevertResult{}, err
	}
	defer release()
	res := RevertResult{Revert: last}
	var writes []snapshot.Write
	for _, rp := range last.Paths {
		target := snapshot.Entry{Mode: rp.Mode, Blob: rp.Blob}
		switch now := current[rp.Path]; now {
		case target:
			res.Written = append(res.Written, rp.Path)
		case before[rp.Path]:
			writes = append(writes, snapshot.Write{Path: rp.Path, Entry: target})
		default:
			res.Kept = append(res.Kept, rp.Path)
		}
	}
	return s.applyRevert(ctx, d, repo, msgs, cur, writes, res, "revert", func(after string) error {
		return s.opts.Store.FinishRevert(ctx, last.ID, after)
	})
}

// Unrevert отменяет последний откат, законченный или оборвавшийся: пути, которые
// после него никто не менял, возвращаются; изменённые — только названные в overwrite.
func (s *Service) Unrevert(ctx context.Context, id string, overwrite []string) (RevertResult, error) {
	d, x, msgs, err := s.revertDialog(ctx, id)
	if err != nil {
		return RevertResult{}, err
	}
	defer d.mu.Unlock()
	last, ok, err := s.opts.Store.LastRevert(ctx, id)
	if err != nil {
		return RevertResult{}, err
	}
	if !ok || last.State != history.RevertDone && last.State != history.RevertApplying {
		return RevertResult{}, errNothingToUndo
	}
	// Сообщение вернулось в диалог: его текст в поле ввода, если его не меняли, лишний.
	undo := func() error {
		if err := s.opts.Store.UndoRevert(ctx, last.ID); err != nil || last.Kind == history.RevertFiles {
			return err
		}
		i := slices.IndexFunc(msgs, func(m history.Message) bool { return m.ID == last.Message })
		if i < 0 {
			return nil
		}
		text := firstText(msgs[i].Content)
		return s.setDraft(ctx, d, func(old string) string {
			if old == text {
				return ""
			}
			return old
		})
	}
	if last.Kind == history.RevertDialog {
		if err := undo(); err != nil {
			return RevertResult{}, err
		}
		last.State = history.RevertUndone
		s.emit(d, Event{Kind: EventRevert, Revert: &last})
		return RevertResult{Revert: last}, nil
	}
	repo, release, cur, before, current, err := s.revertState(ctx, x, last)
	if err != nil {
		return RevertResult{}, err
	}
	defer release()
	// Откат как один шаг: от записи перед ним к цели.
	var step snapshot.Step
	for _, rp := range last.Paths {
		step.Changes = append(step.Changes, snapshot.Change{Path: rp.Path, Old: before[rp.Path], New: snapshot.Entry{Mode: rp.Mode, Blob: rp.Blob}})
	}
	res := RevertResult{Revert: last}
	var writes []snapshot.Write
	for _, f := range snapshot.Plan([]snapshot.Step{step}, current) {
		if f.State != snapshot.Clean && !slices.Contains(overwrite, f.Path) {
			res.Kept = append(res.Kept, f.Path)
			continue
		}
		writes = append(writes, snapshot.Write{Path: f.Path, Entry: f.Target})
	}
	return s.applyRevert(ctx, d, repo, msgs, cur, writes, res, "unrevert", func(string) error { return undo() })
}

// revertState — снимок перед повтором или отменой и записи путей отката до него и сейчас.
func (s *Service) revertState(ctx context.Context, x history.Session, last history.Revert) (repo *snapshot.Repo, release func(), cur snapshot.Snapshot, before, current map[string]snapshot.Entry, err error) {
	if x, err = s.execution(ctx, x.ID, 0, last.Message); err != nil {
		return
	}
	if repo, err = s.snapshots(ctx, x.Repo); err != nil {
		return
	}
	if ok, hErr := repo.Has(ctx, last.Before); hErr != nil || !ok {
		err = errors.Join(hErr, errors.New(s.snapshotsGone()+": files cannot be reverted"))
		return
	}
	if release, err = s.copyLock(ctx, x.Repo); err != nil {
		return
	}
	paths := make([]string, 0, len(last.Paths))
	for _, rp := range last.Paths {
		paths = append(paths, rp.Path)
	}
	cur, err = repo.Take(ctx, keepRef(x.ID), nil)
	if err == nil {
		before, err = repo.Entries(ctx, last.Before, paths)
	}
	if err == nil {
		current, err = repo.Entries(ctx, cur.Tree, paths)
	}
	if err != nil {
		release()
	}
	return
}

// applyRevert пишет пути, записывает изменения действием tool и, если всё записано,
// зовёт finish со снимком после; d.mu взят.
func (s *Service) applyRevert(ctx context.Context, d *dialog, repo *snapshot.Repo, msgs []history.Message, before snapshot.Snapshot, writes []snapshot.Write, res RevertResult, tool string, finish func(after string) error) (RevertResult, error) {
	for _, w := range repo.Apply(ctx, writes) {
		if w.Err != nil {
			res.Failed = append(res.Failed, FailedPath{Path: w.Path, Error: w.Err.Error()})
			continue
		}
		res.Written = append(res.Written, w.Path)
	}
	slices.Sort(res.Written)
	slices.Sort(res.Kept)
	bg := context.WithoutCancel(ctx)
	after, err := repo.TakeAfter(bg, keepRef(d.id), nil, before)
	if err != nil {
		return res, fmt.Errorf("snapshot after the revert: %w", err)
	}
	if after.Tree != before.Tree {
		var last int64
		if len(msgs) > 0 {
			last = msgs[len(msgs)-1].ID
		}
		x, err := s.execution(bg, d.id, 0, 0)
		if err != nil {
			return res, fmt.Errorf("record the revert: %w", err)
		}
		a := history.Action{SessionID: d.id, Message: last, Tool: tool, Before: before.Tree, After: after.Tree, Head: userHead(bg, x.Repo)}
		if _, err := s.opts.Store.AddAction(bg, a); err != nil {
			return res, fmt.Errorf("record the revert: %w", err)
		}
	}
	if len(res.Failed) == 0 {
		if err := finish(after.Tree); err != nil {
			return res, err
		}
	}
	if rev, ok, err := s.opts.Store.LastRevert(bg, d.id); err == nil && ok {
		res.Revert = rev
	}
	rev := res.Revert
	s.emit(d, Event{Kind: EventRevert, Revert: &rev})
	return res, nil
}
