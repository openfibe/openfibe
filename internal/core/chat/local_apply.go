package chat

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/run"
)

// ApplyLocal принимает именно просмотренный патч. Права на перенос в проект не меняются.
func (s *Service) ApplyLocal(ctx context.Context, id string, turn int, checksum string) (ApplyResult, error) {
	var res ApplyResult
	d, _, msgs, err := s.revertDialog(ctx, id)
	if err != nil {
		return res, err
	}
	defer d.mu.Unlock()
	rows, err := s.opts.Store.LocalAttempts(ctx, id)
	if err != nil {
		return res, err
	}
	index := slices.IndexFunc(rows, func(a history.LocalAttempt) bool { return a.Turn == turn })
	if index < 0 {
		return res, errors.New("local attempt not found")
	}
	a := rows[index]
	if a.State != "ready" || a.Patch == "" || len(a.Files) == 0 || len(a.Checks) == 0 || checksum != a.Checksum || localChecksum(a) != checksum {
		return res, errors.New("local patch is unavailable or changed")
	}
	for _, check := range a.Checks {
		if check.Outcome != "passed" {
			return res, errors.New("local checks incomplete")
		}
	}
	var message int64
	for _, m := range msgs {
		if m.Turn == turn && m.Role == "user" && m.RevertedBy == 0 {
			message = m.ID
		}
	}
	if message == 0 || d.follow.Enabled() || s.opts.WorktreeRoot == "" {
		return res, errors.New("local patch no longer available in this chat")
	}
	x, err := s.execution(ctx, id, 0, message)
	if err != nil {
		return res, err
	}
	if x.Mode != ModeBuild {
		return res, errors.New("switch to Build to apply a local patch")
	}
	release, err := s.copyLock(ctx, x.Repo)
	if err != nil {
		return res, err
	}
	defer release()
	if err := s.specGuard(ctx, id, "local", false); err != nil {
		return ApplyResult{}, err
	}
	if task, ok, e := s.opts.Store.ActiveTask(ctx, id); e != nil {
		return res, e
	} else if ok && task.Policy.Profile != "" {
		return res, errors.New("task policy requires the regular workflow")
	}
	base := userHead(ctx, x.Repo)
	if base == "" {
		return res, errors.New("read current chat base")
	}
	if base != a.Base {
		return res, s.staleLocal(d, a, errors.New("chat base changed, repeat local checks"))
	}
	current, e := localFiles(x.Repo, a.Files)
	if e != nil {
		if errors.Is(e, os.ErrNotExist) || errors.Is(e, errLocalType) {
			return res, s.staleLocal(d, a, e)
		}
		return res, e
	}
	if !maps.Equal(current, a.BeforeFiles) {
		return res, s.staleLocal(d, a, errors.New("local inputs changed"))
	}
	if _, e = cleanLocal(ctx, x.Repo); e != nil {
		if retryApplyState(ctx, x.Repo, a) == "stale" {
			return res, s.staleLocal(d, a, e)
		}
		return res, e
	}
	cfg, e := s.opts.Config(x.Repo)
	if e != nil {
		return res, e
	}
	if e = run.CheckRepoTrust(ctx, cfg); e != nil {
		return res, e
	}
	rules, _, e := repoRules(x.Repo)
	if e != nil {
		return res, e
	}
	_, required, e := localChecks(ctx, x.Repo, base, cfg, a.Files, rules)
	if e != nil {
		return res, e
	}
	if !slices.EqualFunc(required, a.Checks, func(cmd string, ch history.LocalCheck) bool { return cmd == ch.Command }) {
		return res, s.staleLocal(d, a, errors.New("required checks changed"))
	}
	diff := []byte(a.Patch)
	if _, err = gitOut(ctx, x.Repo, diff, "apply", "--check", "-"); err != nil {
		if retryApplyState(ctx, x.Repo, a) == "stale" {
			return res, s.staleLocal(d, a, err)
		}
		return res, fmt.Errorf("check local patch: %w", err)
	}
	res = ApplyResult{Branch: "local edit", Files: a.Files}
	res, err = s.applyChatPatch(ctx, d, x, msgs, history.Run{}, res, diff, &a)
	if err != nil {
		if a.State != "applying" {
			if retryApplyState(context.WithoutCancel(ctx), x.Repo, a) == "stale" {
				return res, s.staleLocal(d, a, err)
			}
			return res, err
		}
		bg := context.WithoutCancel(ctx)
		if e := s.releasePending(bg, id, &a); e != nil {
			a.Error = errors.Join(err, e).Error()
			return res, errors.Join(err, e, s.publishLocal(d, a))
		}
		if exchanged(x.Repo, a) {
			s.reconcileLocal(bg, id, &a)
			a.Error = errors.Join(err, errors.New(a.Error)).Error()
		} else {
			// В каталоге могут быть посторонние записи. Они остаются вместе с копией.
			a.State = retryApplyState(bg, x.Repo, a)
			a.Error = err.Error()
			a.BeforeTree, a.ApplyMessage = "", 0
		}
	} else {
		a.State = "applied"
		if e := s.publishLocal(d, a); e != nil {
			s.emit(d, Event{Kind: EventNotice, Notice: e.Error()})
		}
		// Ссылки на обе версии остаются в закрытой папке до удаления копии.
		// Даже после проверки имени файл может быть заменён извне.
		return res, nil
	}
	return res, errors.Join(err, s.publishLocal(d, a))
}

func (s *Service) staleLocal(d *dialog, a history.LocalAttempt, reason error) error {
	a.State, a.Error = "stale", reason.Error()
	return errors.Join(reason, s.publishLocal(d, a))
}

func localFiles(root string, files []string) (map[string]string, error) {
	result := map[string]string{}
	for _, f := range files {
		if err := plainLocalFile(root, f); err != nil {
			return nil, err
		}
		path := filepath.Join(root, f)
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read local input: %w", err)
		}
		result[f] = treeToken(string(b))
	}
	return result, nil
}

// Запись действия подтверждает применение. До неё возвращаем только известные версии файлов.
func (s *Service) reconcileLocal(ctx context.Context, id string, a *history.LocalAttempt) {
	state, err := s.recoverApply(ctx, id, a)
	a.State = state
	if err != nil {
		a.State = "conflict"
		a.Error = fmt.Sprintf("inspect chat copy before continuing: %v", err)
	} else if state == "interrupted" {
		a.Error = "local application interrupted, original files restored"
	}
}

func (s *Service) recoverApply(ctx context.Context, id string, pending *history.LocalAttempt) (state string, err error) {
	a := *pending
	if a.BeforeTree == "" || a.ApplyMessage == 0 || s.opts.WorktreeRoot == "" || localChecksum(a) != a.Checksum {
		return "", errors.New("missing local recovery data")
	}
	x, err := s.execution(ctx, id, 0, a.ApplyMessage)
	if err != nil {
		return "", err
	}
	if a.ExchangeDir != "" {
		pending.IndexPending = true
		if err = s.opts.Store.SaveLocal(ctx, id, *pending); err != nil {
			return "", err
		}
		guard, e := guardLocalIndex(ctx, x.Repo, a.ExchangeDir, a.Base)
		if e != nil {
			pending.IndexPending = guard.pending
			return "", e
		}
		defer func() {
			releaseErr := guard.release()
			pending.IndexPending = releaseErr != nil
			err = errors.Join(err, releaseErr)
		}()
		return "interrupted", rollbackExchange(x.Repo, a)
	}
	if userHead(ctx, x.Repo) != a.Base {
		return "", errors.New("local base changed")
	}
	var restore []string
	for _, f := range a.Files {
		current, err := localFiles(x.Repo, []string{f})
		if errors.Is(err, os.ErrNotExist) {
			restore = append(restore, f)
			continue
		}
		if err != nil {
			return "", err
		}
		if current[f] == a.BeforeFiles[f] {
			continue
		}
		if mode, ok := a.Permissions[f]; ok {
			fi, e := os.Lstat(filepath.Join(x.Repo, f))
			if e != nil {
				return "", e
			}
			if uint32(fi.Mode().Perm()) != mode {
				return "", errors.New("local file permissions changed")
			}
		}
		if current[f] != a.AfterFiles[f] {
			return "", errors.New("local file changed outside application")
		}
		restore = append(restore, f)
	}
	if len(restore) > 0 {
		if _, err := gitOut(ctx, x.Repo, nil, append([]string{"diff", "--cached", "--quiet", "HEAD", "--"}, restore...)...); err != nil {
			return "", err
		}
		repo, err := s.snapshots(ctx, x.Repo)
		if err != nil {
			return "", err
		}
		if err = restoreFiles(ctx, repo, a.BeforeTree, restore); err != nil {
			return "", err
		}
		for _, f := range restore {
			if mode, ok := a.Permissions[f]; ok {
				if err := os.Chmod(filepath.Join(x.Repo, f), os.FileMode(mode).Perm()); err != nil {
					return "", fmt.Errorf("restore local permissions: %w", err)
				}
			}
		}
	}
	return "interrupted", nil
}

// Git заменяет файлы в отдельной копии. В диалоге каждое переименование атомарно.
func installLocal(ctx context.Context, root string, a history.LocalAttempt) (err error) {
	ws, err := gitx.NewRepo(root).CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: fmt.Sprintf("local-%d-%d", a.Turn, time.Now().UnixNano()), Name: "apply", BaseCommit: a.Base})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, ws.Cleanup(context.WithoutCancel(ctx))) }()
	if err = ws.ApplyPatch(ctx, a.Patch); err != nil {
		return err
	}
	after, err := localFiles(ws.Path, a.Files)
	if err != nil {
		return err
	}
	if !maps.Equal(after, a.AfterFiles) {
		return errors.New("prepared local files differ from checked patch")
	}
	if base, e := cleanLocal(ctx, root); e != nil || base != a.Base {
		return errors.Join(e, errors.New("local base changed during preparation"))
	}
	for i, f := range a.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		dst := filepath.Join(root, f)
		src := filepath.Join(ws.Path, f)
		current, e := localFiles(root, []string{f})
		if e != nil {
			return e
		}
		if current[f] != a.BeforeFiles[f] {
			return errors.New("local file changed during application")
		}
		if err = swapLocalFile(root, src, dst, a, i); err != nil {
			return err
		}
	}
	return nil
}

// Вторая ссылка на подготовленный файл отличает незавершённый обмен от уже
// исполненного, даже если редактор записал точно такое же содержимое.
func exchangePaths(root string, a history.LocalAttempt, i int) (string, string) {
	path := filepath.Join(root, ".fibe", a.ExchangeDir, fmt.Sprint(i))
	return path, path + ".new"
}

func swapLocalFile(root, src, dst string, a history.LocalAttempt, i int) error {
	old, prepared := exchangePaths(root, a, i)
	if len(blockedParents(root, []string{a.Files[i], filepath.Join(".fibe", a.ExchangeDir, "0")})) > 0 {
		return errors.New("invalid local exchange path")
	}
	// Каталог временных копий может находиться на другом томе.
	data, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read prepared local file: %w", err)
	}
	file, err := os.OpenFile(prepared, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("prepare local file: %w", err)
	}
	if _, err = file.Write(data); err == nil {
		err = file.Chmod(os.FileMode(a.Permissions[a.Files[i]]).Perm())
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("write prepared local file: %w", err)
	}
	if !matchesLocal(prepared, a.AfterFiles[a.Files[i]], a.Permissions[a.Files[i]]) {
		return errors.New("prepared content changed")
	}
	if err := os.Link(prepared, old); err != nil {
		return fmt.Errorf("stage local file: %w", err)
	}
	if err := exchangeLocal(old, dst); err != nil {
		return fmt.Errorf("exchange local file: %w", err)
	}
	f := a.Files[i]
	if !matchesLocal(old, a.BeforeFiles[f], a.Permissions[f]) {
		return errors.New("original file changed during exchange")
	}
	return nil
}

func matchesLocal(path, hash string, mode uint32) bool {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || uint32(fi.Mode().Perm()) != mode {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && treeToken(string(data)) == hash
}

func verifyInstalled(root string, a history.LocalAttempt) error {
	for i, f := range a.Files {
		old, _ := exchangePaths(root, a, i)
		if !matchesLocal(old, a.BeforeFiles[f], a.Permissions[f]) || !matchesLocal(filepath.Join(root, f), a.AfterFiles[f], a.Permissions[f]) {
			return errors.New("local file changed during exchange")
		}
	}
	return nil
}

// Вытесненную версию возвращаем даже при несовпадении с исходным снимком.
// Если изменилось и место назначения, сохраняем обе версии для ручного разбора.
func rollbackExchange(root string, a history.LocalAttempt) error {
	if filepath.Base(a.ExchangeDir) != a.ExchangeDir || !strings.HasPrefix(a.ExchangeDir, "local-apply-") {
		return errors.New("invalid local exchange directory")
	}
	dir := filepath.Join(root, ".fibe", a.ExchangeDir)
	if len(blockedParents(root, []string{filepath.Join(".fibe", a.ExchangeDir, "0")})) != 0 {
		return errors.New("invalid local exchange path")
	}
	var conflict error
	for i, f := range a.Files {
		old, prepared := exchangePaths(root, a, i)
		displaced, err := os.Lstat(old)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		incoming, err := os.Lstat(prepared)
		if err != nil {
			return err
		}
		if os.SameFile(displaced, incoming) {
			if !matchesLocal(old, a.AfterFiles[f], a.Permissions[f]) {
				conflict = fmt.Errorf("concurrent edit retained in %s", dir)
			}
			continue
		}
		dst := filepath.Join(root, f)
		installed, e := os.Lstat(dst)
		if e != nil || !os.SameFile(installed, incoming) || !matchesLocal(dst, a.AfterFiles[f], a.Permissions[f]) || len(blockedParents(root, []string{f})) > 0 {
			conflict = fmt.Errorf("external changes detected, previous files retained in %s", dir)
			continue
		}
		if e = exchangeLocal(old, dst); e != nil {
			return fmt.Errorf("restore displaced file: %w", e)
		}
		reverted, e := os.Lstat(old)
		if e != nil || !os.SameFile(reverted, incoming) || !matchesLocal(old, a.AfterFiles[f], a.Permissions[f]) {
			conflict = fmt.Errorf("concurrent edit retained in %s", dir)
		}
	}
	// Обе ссылки остаются до фиксации отката, чтобы повторное восстановление было безопасно.
	return conflict
}

// Проверяем возможности тома в закрытом каталоге. В каталогах целей только читаем идентификатор монтирования.
func probeLocalExchange(root string, swap func(int) error, mount func(string) (uint64, error), files ...string) (err error) {
	parent := filepath.Join(root, ".fibe")
	if fi, e := os.Lstat(parent); errors.Is(e, os.ErrNotExist) {
		parent = root
	} else if e != nil {
		return e
	} else if !fi.IsDir() {
		return errors.New("invalid local exchange root")
	}
	volume, err := mount(parent)
	if err != nil {
		return err
	}
	for _, f := range files {
		if err = plainLocalFile(root, f); err != nil {
			return err
		}
		dest := filepath.Dir(filepath.Join(root, f))
		if err = localWritable(dest, filepath.Join(root, f)); err != nil {
			return fmt.Errorf("check local target directory: %w", err)
		}
		for _, path := range []string{dest, filepath.Join(root, f)} {
			target, e := mount(path)
			if e != nil {
				return e
			}
			if target != volume {
				return errors.New("local target is on a different mount")
			}
		}
	}
	dir, err := os.MkdirTemp(parent, ".exchange-")
	if err != nil {
		return err
	}
	probe, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, probe.Close()) }()
	handle, e := probe.Open(".")
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, handle.Close()) }()
	info, e := handle.Stat()
	if e != nil {
		return e
	}
	defer func() {
		current, e := os.Lstat(dir)
		if e != nil || !os.SameFile(info, current) {
			err = errors.Join(err, errors.New("exchange probe directory changed"), e)
			return
		}
		err = errors.Join(err, os.Remove(dir))
	}()
	for _, name := range []string{"old", "new"} {
		f, e := probe.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, probe.Remove(name)) }()
		if e = f.Close(); e != nil {
			return e
		}
	}
	if err = probe.Link("old", "link"); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, probe.Remove("link")) }()
	return swap(int(handle.Fd()))
}

// До первого обмена ошибка подготовки не меняет проверенный результат.
func retryApplyState(ctx context.Context, root string, a history.LocalAttempt) string {
	if head := userHead(ctx, root); head != "" && head != a.Base {
		return "stale"
	}
	now, err := localFiles(root, a.Files)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errLocalType) || err == nil && !maps.Equal(now, a.BeforeFiles) {
		return "stale"
	}
	return "ready"
}

func exchanged(root string, a history.LocalAttempt) bool {
	for i := range a.Files {
		old, prepared := exchangePaths(root, a, i)
		fi, err := os.Lstat(old)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return true
		}
		incoming, err := os.Lstat(prepared)
		if err != nil || !os.SameFile(fi, incoming) {
			return true
		}
	}
	return false
}
