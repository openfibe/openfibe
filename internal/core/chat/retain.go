package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/snapshot"
	"github.com/openfibe/openfibe/internal/core/store"
)

// SnapshotRetention — срок хранения снимков диалога после его последнего изменения
// по умолчанию; настройка приложения может его продлить.
const SnapshotRetention = config.MinSnapshotDays * 24 * time.Hour

// snapshotsGone — снимков диалога уже нет: срок хранения из настроек.
func (s *Service) snapshotsGone() string {
	return fmt.Sprintf("the snapshots of this chat were removed after %d days", s.retentionDays())
}

// retentionDays — срок хранения в днях для текста; битые настройки — умолчание.
func (s *Service) retentionDays() int {
	app, _ := s.app()
	return int(app.Retention() / (24 * time.Hour))
}

// errPrune — ссылки убраны, а объекты нет: их уберёт следующая уборка.
var errPrune = errors.New("prune snapshot objects")

// shadow — теневой репозиторий проекта, если он есть; проекта может уже не быть.
func (s *Service) shadow(ctx context.Context, repo string) (*snapshot.Repo, bool, error) {
	root, err := s.snapshotRoot()
	if err != nil {
		return nil, false, err
	}
	r, ok, err := snapshot.Existing(root, repo)
	if err != nil || !ok {
		return nil, false, err
	}
	// Проект на месте — тот же Repo, что у ходов (один на проект). От Take и превью уборку
	// отделяет замок рабочей копии, который берёт forget.
	if _, err := os.Stat(repo); err == nil {
		r, err = s.snapshots(ctx, repo)
		return r, err == nil, err
	}
	return r, true, nil
}

// forget убирает снимки диалогов ids одного проекта и, если что-то убрано, их объекты.
// still (nil — все) решает под замком рабочей копии, убирать ли диалог: пока уборка
// ждала замка, в диалоге мог пройти ход.
func (s *Service) forget(ctx context.Context, repo string, ids []string, still func(id string) (bool, error)) error {
	r, ok, err := s.shadow(ctx, repo)
	if err != nil || !ok {
		return err
	}
	release, err := s.copyLock(ctx, repo)
	if err != nil {
		return err
	}
	defer release()
	removed := 0
	for _, id := range ids {
		if still != nil {
			if ok, err := still(id); err != nil {
				return err
			} else if !ok {
				continue
			}
		}
		n, err := r.Forget(ctx, keepRef(id)+"/")
		if err != nil {
			return err
		}
		removed += n
	}
	if removed == 0 {
		return nil
	}
	if err := r.Prune(ctx); err != nil {
		return fmt.Errorf("%w: %w", errPrune, err)
	}
	return nil
}

// Cleanup убирает снимки диалогов, не менявшихся дольше срока хранения: диалог остаётся
// читаемым, откат файлов в нём недоступен. Приложение зовёт его при запуске.
func (s *Service) Cleanup(ctx context.Context) error {
	all, err := s.opts.Store.Sessions(ctx, "", "")
	if err != nil {
		return fmt.Errorf("clean up snapshots: %w", err)
	}
	app, err := s.app()
	if err != nil {
		return fmt.Errorf("clean up snapshots: %w", err) // срок неизвестен — ничего не убираем
	}
	cutoff := time.Now().Add(-app.Retention())
	expired := map[string][]string{}
	var repos []string
	for _, x := range all {
		if !x.UpdatedAt.Before(cutoff) {
			continue
		}
		if expired[x.Repo] == nil {
			repos = append(repos, x.Repo)
		}
		expired[x.Repo] = append(expired[x.Repo], x.ID)
	}
	expiredNow := func(id string) (bool, error) {
		x, err := s.opts.Store.Session(ctx, id)
		if errors.Is(err, history.ErrNotFound) {
			return false, nil // удалён: его снимки убрал Delete
		}
		return err == nil && x.UpdatedAt.Before(cutoff), err
	}
	var errs []error
	for _, repo := range repos {
		if err := s.forget(ctx, repo, expired[repo], expiredNow); err != nil {
			errs = append(errs, fmt.Errorf("clean up snapshots of %s: %w", repo, err))
		}
	}
	return errors.Join(errs...)
}

// ProjectData — данные приложения о проекте: число диалогов и размер его снимков.
type ProjectData struct {
	Chats         int
	SnapshotBytes int64
}

// ProjectData описывает данные приложения о проекте repo.
func (s *Service) ProjectData(ctx context.Context, repo string) (ProjectData, error) {
	key, err := store.RepoKey(repo)
	if err != nil {
		return ProjectData{}, fmt.Errorf("project data: %w", err)
	}
	all, err := s.opts.Store.Sessions(ctx, key, "")
	if err != nil {
		return ProjectData{}, fmt.Errorf("project data: %w", err)
	}
	out := ProjectData{Chats: len(all)}
	r, ok, err := s.shadow(ctx, key)
	if err != nil {
		return ProjectData{}, fmt.Errorf("project data: %w", err)
	}
	if ok {
		if out.SnapshotBytes, err = r.Size(); err != nil {
			return ProjectData{}, fmt.Errorf("project data: %w", err)
		}
	}
	return out, nil
}

// DeleteProject удаляет диалоги проекта repo и его теневой репозиторий снимков.
// Файлы проекта, .fibe/runs и журнал fibe не трогает (спека app-settings
// «Удаление данных проекта»).
func (s *Service) DeleteProject(ctx context.Context, repo string) error {
	key, err := store.RepoKey(repo)
	if err != nil {
		return fmt.Errorf("delete project data: %w", err)
	}
	all, err := s.opts.Store.Sessions(ctx, key, "")
	if err != nil {
		return fmt.Errorf("delete project data: %w", err)
	}
	for _, x := range all {
		// Снимки уйдут целиком ниже: недоубранные объекты диалога не помеха.
		if err := s.Delete(ctx, x.ID); err != nil && !errors.Is(err, errPrune) {
			return fmt.Errorf("delete project data: %w", err)
		}
	}
	release, err := s.copyLock(ctx, key)
	if err != nil {
		return fmt.Errorf("delete project data: %w", err)
	}
	defer release()
	r, ok, err := s.shadow(ctx, key)
	if err != nil {
		return fmt.Errorf("delete project data: %w", err)
	}
	if ok {
		if err := r.Remove(); err != nil {
			return fmt.Errorf("delete project data: %w", err)
		}
	}
	// Следующий снимок проекта откроет новый теневой репозиторий.
	s.mu.Lock()
	delete(s.snaps, key)
	s.mu.Unlock()
	return nil
}
