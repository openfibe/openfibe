package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/openfibe/openfibe/internal/core/snapshot"
)

// SnapshotRetention — сколько хранятся снимки диалога после его последнего изменения.
const SnapshotRetention = 30 * 24 * time.Hour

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
	// Проект на месте — тот же Repo, что у ходов: его мьютекс общий.
	if _, err := os.Stat(repo); err == nil {
		r, err = s.snapshots(ctx, repo)
		return r, err == nil, err
	}
	return r, true, nil
}

// forget убирает снимки диалогов ids одного проекта и, если что-то убрано, их объекты.
func (s *Service) forget(ctx context.Context, repo string, ids []string) error {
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

// Cleanup убирает снимки диалогов, не менявшихся SnapshotRetention: диалог остаётся
// читаемым, откат файлов в нём недоступен. Приложение зовёт его при запуске.
func (s *Service) Cleanup(ctx context.Context) error {
	all, err := s.opts.Store.Sessions(ctx, "", "")
	if err != nil {
		return fmt.Errorf("clean up snapshots: %w", err)
	}
	cutoff := time.Now().Add(-SnapshotRetention)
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
	var errs []error
	for _, repo := range repos {
		if err := s.forget(ctx, repo, expired[repo]); err != nil {
			errs = append(errs, fmt.Errorf("clean up snapshots of %s: %w", repo, err))
		}
	}
	return errors.Join(errs...)
}
