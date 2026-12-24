package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// TreeView — состояние вкладки и подтверждаемое действие.
type TreeView struct {
	ID, Source, Root, State, Branch, SourceBranch, Base, Reason, Token, Diff string
	Paths                                                                    []string
	Pairs                                                                    map[string]string
	// Skipped — изменённые пути, которые не копируются и не переносятся: ссылки и
	// другие файлы не обычного типа.
	Skipped []string
}

func expected(t history.Tree) gitx.Checkout {
	return gitx.Checkout{Top: t.Path, Common: t.Common, GitDir: t.GitDir, Branch: t.Branch}
}

func (s *Service) execution(ctx context.Context, id string, runID, message int64) (history.Session, error) {
	x, err := s.opts.Store.Session(ctx, id)
	if err == nil && s.opts.WorktreeRoot == "" {
		journal, e := s.opts.Store.Cleanup(ctx, id)
		if e != nil {
			return x, e
		}
		if journal.ID != "" {
			return x, errors.New("the chat copy is unavailable, start a new chat")
		}
	}
	if err != nil || s.opts.WorktreeRoot == "" {
		return x, err
	}
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return x, err
	}
	if t.ID == "" {
		st, e := folderState(ctx, x.Repo)
		if e != nil {
			return x, e
		}
		switch st {
		case gitx.StateOutside:
			return x, nil
		case gitx.StateEmpty:
			return x, errors.New("create the first commit before starting a chat worktree")
		}
		return x, errors.New("choose a base for this chat worktree before continuing")
	}
	if t.Project != x.Repo || t.State != "ready" || t.Pending != "" {
		return x, fmt.Errorf("check unavailable worktree %s", t.Path)
	}
	if runID > 0 && runID <= t.OldRun || message > 0 && message <= t.OldMessage {
		return x, errors.New("cannot restore files from a previous worktree")
	}
	if _, err = gitx.VerifyPersistent(ctx, t.Root, expected(t)); err != nil {
		return x, err
	}
	x.Repo = t.Root
	return x, nil
}

// folderState — состояние папки для выбора режима. Общий режим — только когда
// достоверно нет репозитория: без программы git папка с записью .git недоступна,
// а без записи считается папкой вне Git (StateOutside).
func folderState(ctx context.Context, dir string) (gitx.State, error) {
	st, err := gitx.StateOf(ctx, dir)
	if err != nil || st != gitx.StateMissing {
		return st, err
	}
	found, err := gitx.Marked(dir)
	if err != nil {
		return "", err
	}
	if found != "" {
		return "", fmt.Errorf("git is not installed, and %s holds a repository: install git to prepare the chat copy", found)
	}
	return gitx.StateOutside, nil
}

func (s *Service) source(ctx context.Context, x history.Session) (string, error) {
	if x.ParentID == "" {
		return x.Repo, nil
	}
	p, err := s.opts.Store.Tree(ctx, x.ParentID)
	if err != nil {
		return "", err
	}
	if p.ID == "" {
		return x.Repo, nil
	}
	if p.State != "ready" || p.Pending != "" {
		return "", errors.New("check the parent chat copy before forking")
	}
	if _, err = gitx.VerifyPersistent(ctx, p.Root, expected(p)); err != nil {
		return "", err
	}
	return p.Root, nil
}

func viewOf(t history.Tree) TreeView {
	return TreeView{ID: t.ID, State: t.State, Root: t.Root, Source: t.Source, SourceBranch: t.BaseBranch, Base: t.Base, Branch: t.Branch}
}

func (s *Service) lockPaths(ctx context.Context, roots ...string) (func(), error) {
	slices.Sort(roots)
	var releases []func()
	release := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}
	for _, p := range slices.Compact(roots) {
		done, err := s.copyLock(ctx, p)
		if err != nil {
			release()
			return nil, err
		}
		releases = append(releases, done)
	}
	return release, nil
}

// newChatBase выбирает вершину локальной ветки, не обращаясь к сети и рабочим файлам.
func newChatBase(ctx context.Context, src string) (gitx.LocalBranch, error) {
	branches, err := gitx.NewRepo(src).LocalBranches(ctx)
	if err != nil {
		return gitx.LocalBranch{}, fmt.Errorf("select chat base: %w", err)
	}
	for _, name := range []string{"dev", "main", "master"} {
		for _, b := range branches {
			if b.Name == name {
				return b, nil
			}
		}
	}
	return gitx.LocalBranch{}, errors.New("create chat: no local base branch found (expected dev, main or master)")
}

// startTree создаёт чистую копию для нового диалога. Выбор правок остаётся
// у ответвлений и старых диалогов без привязки.
func (s *Service) startTree(ctx context.Context, x history.Session, action, token string, files []string) (TreeView, error) {
	src, err := s.source(ctx, x)
	if err != nil {
		return TreeView{}, err
	}
	v := TreeView{ID: x.ID, Source: src, Root: src, State: "shared"}
	st, err := folderState(ctx, src)
	if err != nil {
		v.State, v.Root, v.Reason = "unavailable", "", err.Error()
		return v, nil
	}
	if st == gitx.StateOutside {
		return v, nil
	}
	v.Root = ""
	fresh := action == "auto" && x.ParentID == ""
	if st == gitx.StateEmpty && !fresh {
		v.State = "empty"
		v.Reason = "create the first commit and check again"
		return v, nil
	}
	// Показ выбора только читает источник; замок нужен, когда копия создаётся.
	if action == "create" || action == "auto" {
		// Ограничиваем только ожидание источника, а не операции Git под замком.
		wait, cancel := context.WithTimeout(ctx, 3*time.Second)
		unlock, err := s.copyLock(wait, src)
		cancel()
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			if action == "auto" && !fresh {
				// Для ответвления оставляем выбор правок родителя.
				v.State = "choose"
				return v, nil
			}
			return v, errors.New("source folder is busy, try creating the chat copy again")
		}
		if err != nil {
			return v, err
		}
		defer unlock()
	}
	inspect := gitx.InspectCheckout
	if fresh {
		inspect = gitx.InspectRegistration
	}
	info, err := inspect(ctx, src)
	if err != nil {
		return v, err
	}
	v.State, v.Base, v.SourceBranch = "choose", info.Head, info.Branch
	// Сводка подтверждает только чистый HEAD. По ней нельзя импортировать файлы.
	headToken := "head:" + treeToken(src, info.Common, info.GitDir, info.Branch, info.Head)
	var selected treeDelta
	var sourceTree string
	switch {
	case fresh:
		base, err := newChatBase(ctx, src)
		if err != nil {
			return v, err
		}
		// Подпапка проекта может существовать только в текущей ветке.
		if dir := strings.TrimSuffix(info.Prefix, "/"); dir != "" {
			kind, err := gitOut(ctx, src, nil, "cat-file", "-t", base.SHA+":"+dir)
			if err != nil {
				return v, fmt.Errorf("check project folder %s on %s: %w", dir, base.Name, err)
			}
			if strings.TrimSpace(string(kind)) != "tree" {
				return v, fmt.Errorf("check project folder %s on %s: not a directory", dir, base.Name)
			}
		}
		v.Base, v.SourceBranch = base.SHA, base.Name
	case action == "summary":
		v.Token = headToken
		return v, nil
	case action == "auto":
		paths, err := localPaths(ctx, src, info.Head)
		if err != nil || len(paths.Paths) > 0 || len(paths.Skipped) > 0 {
			return v, err
		}
	case strings.HasPrefix(token, "head:"):
		if token != headToken || len(files) != 0 {
			return v, errors.New("refresh the chat copy before continuing")
		}
	default:
		delta, err := localDelta(ctx, src, info.Head)
		if err != nil {
			return v, err
		}
		v.Paths, v.Pairs, v.Skipped, v.Token = delta.Paths, delta.Pairs, delta.Skipped, treeToken(src, info.Branch, delta.Token)
		if token == "" {
			return v, nil
		}
		if token != v.Token {
			return v, errors.New("source changed, refresh before copying files")
		}
		sourceTree = delta.Tree
		if len(files) > 0 {
			selected, err = selectedPatch(ctx, src, info.Head, delta, files)
			if err != nil {
				return v, err
			}
		}
	}
	if selected.Tree == "" {
		base, err := gitOut(ctx, src, nil, "rev-parse", v.Base+"^{tree}")
		if err != nil {
			return v, err
		}
		selected.Tree = strings.TrimSpace(string(base))
	}
	home := s.opts.WorktreeRoot
	if err = os.MkdirAll(home, 0700); err != nil {
		return v, fmt.Errorf("prepare worktree storage: %w", err)
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return v, fmt.Errorf("resolve worktree storage: %w", err)
	}
	path := filepath.Join(home, treeToken(x.Repo)[:24], x.ID)
	if !filepath.IsLocal(x.ID) || strings.ContainsAny(x.ID, "/\\.") {
		return v, errors.New("invalid chat identifier")
	}
	t, err := s.opts.Store.ReserveTree(ctx, history.Tree{SourceGitDir: info.GitDir, ID: x.ID, Path: path, Source: src, Root: filepath.Join(path, info.Prefix), Common: info.Common, Branch: "fibe/session-" + x.ID, Base: v.Base, BaseBranch: v.SourceBranch, Baseline: selected.Tree})
	if err != nil {
		return v, err
	}
	added, err := gitx.AddPersistent(ctx, src, path, t.Branch, t.Base)
	if err != nil {
		return viewOf(t), err
	}
	t.GitDir = added.GitDir
	if t, err = s.opts.Store.SaveTree(ctx, t); err != nil {
		return viewOf(t), err
	}
	if err = applyTreePatch(ctx, t.Root, selected); err != nil {
		return viewOf(t), err
	}
	if action == "auto" && !fresh {
		sourceTree = selected.Tree
	}
	if sourceTree != "" {
		check, err := localDelta(ctx, src, info.Head)
		if err != nil {
			return viewOf(t), err
		}
		if check.Tree != sourceTree {
			return viewOf(t), errors.New("source changed during worktree preparation")
		}
	}
	now, err := inspect(ctx, src)
	if err != nil {
		return viewOf(t), err
	}
	if info != now {
		return viewOf(t), errors.New("source changed during worktree preparation")
	}
	return s.finishTree(ctx, t)
}

func (s *Service) finishTree(ctx context.Context, t history.Tree) (TreeView, error) {
	got, err := gitx.VerifyPersistent(ctx, t.Root, expected(t))
	if err != nil {
		return viewOf(t), err
	}
	d, err := localDelta(ctx, t.Root, t.Base)
	if err != nil {
		return viewOf(t), err
	}
	if d.Tree != t.Baseline || got.Head != t.Base {
		return viewOf(t), errors.New("incomplete worktree, check the local files")
	}
	if _, err = gitOut(ctx, t.Root, nil, "update-ref", "refs/fibe/chat/"+t.ID, t.Baseline); err != nil {
		return viewOf(t), err
	}
	t.State, t.PrepareError = "ready", ""
	t, err = s.opts.Store.SaveTree(ctx, t)
	return viewOf(t), err
}

func (s *Service) initialTree(ctx context.Context, x history.Session, err error) (history.Session, error) {
	if err != nil || s.opts.WorktreeRoot == "" {
		return x, err
	}
	if _, err = s.startTree(ctx, x, "auto", "", nil); err == nil {
		return x, nil
	}
	// До резервирования у нового чата нет своей копии. После него оставляем
	// чат доступным для восстановления и показываем причину при открытии.
	cleanup := context.WithoutCancel(ctx)
	t, lookupErr := s.opts.Store.Tree(cleanup, x.ID)
	if lookupErr != nil {
		return x, errors.Join(err, lookupErr)
	}
	if t.ID == "" {
		return history.Session{}, errors.Join(err, s.opts.Store.DeleteSession(cleanup, x.ID))
	}
	t.PrepareError = err.Error()
	if _, saveErr := s.opts.Store.SaveTree(cleanup, t); saveErr != nil {
		return x, errors.Join(err, saveErr)
	}
	return x, nil
}

func (s *Service) currentActions(ctx context.Context, id string) ([]history.Action, error) {
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return nil, err
	}
	from := t.OldMessage
	if from > 0 {
		from++
	}
	return s.opts.Store.Actions(ctx, id, from)
}

func errorIf(why string) error {
	if why == "" {
		return nil
	}
	return errors.New(why)
}

// treeBusy — почему с копией диалога d сейчас нельзя работать; d.mu взят.
// Ход, сжатие, очередь, ждущая ответа карточка и активный прогон роя.
func (s *Service) treeBusy(ctx context.Context, d *dialog) (string, error) {
	if d.gateCancel != nil || d.busy() || d.cancel != nil || len(d.queue) > 0 {
		return "the chat is busy: wait for the turn and its queue to end", nil
	}
	pending, err := s.opts.Store.OpenPending(ctx, d.id)
	if err != nil {
		return "", err
	}
	if len(pending) > 0 {
		return "the chat waits for your answer: answer or stop it first", nil
	}
	runs, err := s.opts.Store.Runs(ctx, d.id)
	if err != nil {
		return "", err
	}
	for _, r := range runs {
		if activeRun(r) {
			return fmt.Sprintf("swarm run %d is %s: wait for it or stop it first", r.ID, r.State), nil
		}
	}
	return "", nil
}

// recoverTree доводит подготовку, прерванную после резервирования, регистрации
// или копирования правок. Чужой каталог, ветка без копии и частичная копия
// остаются как есть: восстановление называет причину и ничего не удаляет.
func (s *Service) recoverTree(ctx context.Context, t history.Tree) (TreeView, error) {
	v := viewOf(t)
	if t.GitDir == "" {
		_, statErr := os.Lstat(t.Path)
		switch {
		case os.IsNotExist(statErr):
			if _, err := gitOut(ctx, t.Source, nil, "rev-parse", "--verify", "-q", "refs/heads/"+t.Branch); err == nil {
				return v, fmt.Errorf("branch %s exists without the chat copy: check it, the app does not reuse it", t.Branch)
			}
			added, err := gitx.AddPersistent(ctx, t.Source, t.Path, t.Branch, t.Base)
			if err != nil {
				return v, err
			}
			t.GitDir = added.GitDir
		case statErr != nil:
			return v, fmt.Errorf("check the chat copy: %w", statErr)
		default:
			got, err := gitx.InspectCheckout(ctx, t.Root)
			if err != nil || got.Common != t.Common || got.Top != t.Path || got.Branch != t.Branch {
				return v, fmt.Errorf("%s is occupied by another folder: the app keeps it", t.Path)
			}
			t.GitDir = got.GitDir
		}
		var err error
		if t, err = s.opts.Store.SaveTree(ctx, t); err != nil {
			return viewOf(t), err
		}
	}
	if _, err := gitx.VerifyPersistent(ctx, t.Root, expected(t)); err != nil {
		return viewOf(t), err
	}
	d, err := localDelta(ctx, t.Root, t.Base)
	if err != nil {
		return viewOf(t), err
	}
	base, err := gitOut(ctx, t.Root, nil, "rev-parse", t.Base+"^{tree}")
	if err != nil {
		return viewOf(t), err
	}
	// Правки не скопированы: копия чиста, базовый снимок переносится заново.
	if d.Tree != t.Baseline && d.Tree == strings.TrimSpace(string(base)) {
		patch, err := treePatch(ctx, t.Root, t.Base, t.Baseline)
		if err != nil {
			return viewOf(t), err
		}
		if err = applyTreePatch(ctx, t.Root, patch); err != nil {
			return viewOf(t), err
		}
	}
	return s.finishTree(ctx, t)
}

// Trees включает копии, пережившие удаление чата.
func (s *Service) Trees(ctx context.Context, project string) ([]TreeView, error) {
	trees, err := s.opts.Store.Trees(ctx, project)
	if err != nil {
		return nil, err
	}
	var out []TreeView
	for _, t := range trees {
		if t.State != "removed" {
			v := viewOf(t)
			if t.Pending != "" {
				v.State = "interrupted"
			}
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *Service) Worktree(ctx context.Context, id, action, token string, files []string) (TreeView, error) {
	if s.opts.WorktreeRoot == "" {
		return TreeView{}, errors.New("worktree storage unavailable")
	}
	read := action == "status" || action == "summary"
	d, err := s.lock(ctx, id)
	if err == nil {
		defer d.mu.Unlock()
		if !read {
			if why, e := s.treeBusy(ctx, d); e != nil || why != "" {
				return TreeView{}, errors.Join(e, errorIf(why))
			}
		}
	} else if action != "remove" || !errors.Is(err, history.ErrNotFound) {
		return TreeView{}, err
	}
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return TreeView{}, err
	}
	if t.ID != "" && action == "create" {
		read = true // повтор запроса: копия уже есть, читается её состояние
	}
	if t.ID == "" {
		if !read && action != "create" {
			return TreeView{}, errors.New("no worktree for this chat")
		}
		x, e := s.opts.Store.Session(ctx, id)
		if e != nil {
			return TreeView{}, e
		}
		if read {
			token = ""
		}
		view, e := s.startTree(ctx, x, action, token, files)
		if e == nil && view.State == "ready" {
			clear(d.sets)
		}
		return view, e
	}
	v := viewOf(t)
	if read {
		switch {
		case t.State == "preparing":
			v.Reason = t.PrepareError
			if v.Reason == "" {
				v.Reason = "preparing the copy was interrupted: finish it or check the folder"
			}
			return v, nil
		case t.State == "removed":
			return v, nil
		case t.Pending != "":
			v.State, v.Reason = "interrupted", "a transfer to the project was interrupted: check it before continuing"
			return v, nil
		case t.State != "ready":
			v.State, v.Reason = "unavailable", "the copy is "+t.State
			return v, nil
		}
		if _, e := gitx.VerifyPersistent(ctx, t.Root, expected(t)); e != nil {
			v.State = "unavailable"
			v.Reason = e.Error()
		}
		return v, nil
	}
	runs, err := s.opts.Store.Runs(ctx, id)
	if err != nil {
		return v, err
	}
	for _, rr := range runs {
		if activeRun(rr) {
			return v, errors.New("swarm is busy")
		}
	}
	unlock, err := s.lockPaths(ctx, t.Source, t.Root)
	if err != nil {
		return v, err
	}
	defer unlock()
	if t.State == "removed" {
		return v, errors.New("the chat copy was removed")
	}
	if action == "remove" {
		return s.removeTree(ctx, t, token)
	}
	if t.State == "preparing" {
		if action != "retry" {
			return v, errors.New("finish preparing the chat copy first")
		}
		return s.recoverTree(ctx, t)
	}
	if t.State != "ready" {
		return v, errors.New("worktree is not ready")
	}
	if t.Source != t.Project {
		release, err := s.lockParent(ctx, t, action != "preview")
		if err != nil {
			return v, err
		}
		defer release()
	}
	return s.transfer(ctx, t, action, token)
}

// related — живая копия с корнем root и копии, переносящие в root (ответвления).
func (s *Service) related(ctx context.Context, t history.Tree) (owner history.Tree, children []string, err error) {
	trees, err := s.opts.Store.Trees(ctx, t.Project)
	if err != nil {
		return owner, nil, err
	}
	for _, o := range trees {
		if o.State == "removed" || o.ID == t.ID {
			continue
		}
		if o.Root == t.Source {
			owner = o
		}
		if o.Source == t.Root {
			children = append(children, o.ID)
		}
	}
	return owner, children, nil
}

// lockParent удерживает родительский диалог до конца записи. Замок пути уже
// взят, поэтому ждать диалог нельзя: родитель сам может ждать этот путь.
func (s *Service) lockParent(ctx context.Context, t history.Tree, writing bool) (func(), error) {
	owner, _, err := s.related(ctx, t)
	if err != nil {
		return nil, err
	}
	if owner.State != "ready" || owner.Pending != "" {
		return nil, errors.New("check the parent chat copy before transferring")
	}
	if _, err := gitx.VerifyPersistent(ctx, owner.Root, expected(owner)); err != nil {
		return nil, err
	}
	if !writing {
		return func() {}, nil
	}
	d, err := s.load(ctx, owner.ID)
	if errors.Is(err, history.ErrNotFound) {
		// История удалена. Путь по-прежнему защищён lockPaths.
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}
	if !d.mu.TryLock() {
		return nil, errors.New("the parent chat is busy: try again when it is idle")
	}
	if why, err := s.treeBusy(ctx, d); err != nil || why != "" {
		d.mu.Unlock()
		return nil, fmt.Errorf("check the parent chat: %w", errors.Join(err, errorIf(why)))
	}
	return d.mu.Unlock, nil
}

// removeTree удаляет копию после подтверждения с её путём. Копию, в которую
// переносят ответвления, не удаляет. Исчезнувший каталог снимает только запись:
// регистрация без каталога убирается git, чужие данные по пути не трогаются.
func (s *Service) removeTree(ctx context.Context, t history.Tree, token string) (TreeView, error) {
	v := viewOf(t)
	if t.Pending != "" {
		return v, errors.New("a transfer to the project was interrupted: check it before removing the copy")
	}
	if token != t.Root {
		return v, errors.New("confirm removal of this exact worktree")
	}
	_, children, err := s.related(ctx, t)
	if err != nil {
		return v, err
	}
	if len(children) > 0 {
		return v, fmt.Errorf("forks of this chat bring their results into this copy (%s): remove their copies first", strings.Join(children, ", "))
	}
	if t.State == "preparing" && t.GitDir == "" {
		// Без подтверждённой регистрации можно отменить лишь пустое резервирование.
		if _, statErr := os.Lstat(t.Path); !os.IsNotExist(statErr) {
			return v, errors.New("check the occupied worktree path before removing the reservation")
		}
		t.State = "removed"
		t, err = s.opts.Store.SaveTree(ctx, t)
		return viewOf(t), err
	}
	if _, statErr := os.Lstat(t.Path); os.IsNotExist(statErr) {
		if err := gitx.RemoveMissing(ctx, expected(t)); err != nil {
			return v, err
		}
	} else if err = gitx.RemovePersistent(ctx, t.Root, expected(t)); err != nil {
		return v, err
	}
	ctx = context.WithoutCancel(ctx)
	t.State = "removed"
	t, err = s.opts.Store.SaveTree(ctx, t)
	if err == nil && v.State == "ready" {
		_, err = gitOut(ctx, t.Common, nil, "update-ref", "-d", "refs/fibe/chat/"+t.ID, t.Baseline)
	}
	return viewOf(t), err
}
