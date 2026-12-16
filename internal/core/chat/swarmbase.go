package chat

import (
	"context"
	"fmt"

	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/store"
)

// SwarmNeed — чего из git не хватает проекту, чтобы запустить рой.
type SwarmNeed string

const (
	NeedGit        SwarmNeed = "git"        // программы git нет
	NeedRepository SwarmNeed = "repository" // папка вне репозитория
	NeedCommit     SwarmNeed = "commit"     // в репозитории нет коммитов
)

// SwarmReady — можно ли передать задачу рою кнопкой.
type SwarmReady struct {
	Unavailable string    // причина; "" — можно
	Needs       SwarmNeed `json:",omitempty"`
}

// whyGit — зачем рою git: словами пользователя, без HEAD и коммитов.
const whyGit = "every candidate works in its own copy of the project and the result comes as a branch"

// swarmNeed — чего не хватает и причина; остальные состояния git — "".
func swarmNeed(ctx context.Context, repo string) (SwarmNeed, string) {
	st, err := gitx.StateOf(ctx, repo)
	if err != nil {
		return "", "the swarm is not available: " + err.Error()
	}
	switch st {
	case gitx.StateMissing:
		return NeedGit, "the swarm needs git, and git is not installed: " + whyGit
	case gitx.StateOutside:
		return NeedRepository, "the swarm needs git: " + whyGit + ". This folder has no git repository yet; the Hand to swarm button creates it"
	case gitx.StateEmpty:
		return NeedCommit, "the swarm needs a saved version of the project: " + whyGit + ". The repository has no commits yet; the Hand to swarm button makes the first one"
	}
	return "", ""
}

// SwarmReady проверяет проект repo заново: git и репозиторий меняются и вне приложения.
func (s *Service) SwarmReady(ctx context.Context, repo string) SwarmReady {
	r := SwarmReady{}
	if r.Unavailable, _ = s.swarmUnavailable(ctx, repo); r.Unavailable != "" {
		// Создавать есть смысл, только если мешает именно git.
		if need, why := swarmNeed(ctx, repo); why == r.Unavailable {
			r.Needs = need
		}
	}
	return r
}

// SwarmBase — что войдёт в первый коммит проекта repo; в проекте ничего не меняется.
func (s *Service) SwarmBase(ctx context.Context, repo string) (gitx.FirstCommit, error) {
	key, err := store.RepoKey(repo)
	if err != nil {
		return gitx.FirstCommit{}, fmt.Errorf("list the files for the swarm: %w", err)
	}
	return gitx.PlanFirstCommit(ctx, key, tools.IsSecret)
}

// CreateSwarmBase создаёт недостающий репозиторий и первый коммит из показанных
// пользователю файлов; зовётся только с его согласия.
func (s *Service) CreateSwarmBase(ctx context.Context, repo string, files []string) (SwarmReady, error) {
	key, err := store.RepoKey(repo)
	if err != nil {
		return SwarmReady{}, fmt.Errorf("create the repository for the swarm: %w", err)
	}
	unlock, err := s.copyLock(ctx, key)
	if err != nil {
		return SwarmReady{}, err
	}
	defer unlock()
	cfg, err := s.swarmConfig(key)
	if err == nil {
		err = run.CheckRepoTrust(ctx, cfg)
	}
	if err != nil {
		return SwarmReady{}, fmt.Errorf("create the repository for the swarm: %w", err)
	}
	if err := gitx.CreateFirstCommit(ctx, key, files, tools.IsSecret); err != nil {
		return SwarmReady{}, err
	}
	return s.SwarmReady(ctx, key), nil
}
