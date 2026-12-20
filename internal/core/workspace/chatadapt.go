package workspace

import (
	"context"
	"fmt"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// treeRemoved — состояние удалённой копии чата в history.Tree (у истории нет
// для него константы; так его пишет internal/core/chat/trees.go).
const treeRemoved = "removed"

// HistorySessions — адаптер history.Store к Sessions для всех проектов.
func HistorySessions(st *history.Store) Sessions {
	return &historySessions{st: st}
}

type historySessions struct {
	st *history.Store
}

func (a *historySessions) ListSessions(ctx context.Context) ([]Session, error) {
	xs, err := a.st.Sessions(ctx, "", "")
	if err != nil {
		return nil, fmt.Errorf("list chat sessions: %w", err)
	}
	// Сеанс со своей копией чата (session-worktrees) работает в её каталоге, а не
	// в корне проекта: привязываем его к копии, иначе ворктри копии с идущим
	// ходом выглядел бы свободным. Удалённая копия больше не рабочая.
	copies := map[string]map[string]string{} // проект → сеанс → путь копии
	out := make([]Session, 0, len(xs))
	for _, x := range xs {
		byID, ok := copies[x.Repo]
		if !ok {
			trees, tErr := a.st.Trees(ctx, x.Repo)
			if tErr != nil {
				return nil, fmt.Errorf("list chat worktrees: %w", tErr)
			}
			byID = make(map[string]string, len(trees))
			for _, t := range trees {
				if t.Path != "" && t.State != treeRemoved {
					byID[t.ID] = t.Path
				}
			}
			copies[x.Repo] = byID
		}
		repo := x.Repo
		if p, ok := byID[x.ID]; ok {
			repo = p
		}
		out = append(out, Session{ID: x.ID, Repo: repo, UpdatedAt: x.UpdatedAt})
	}
	return out, nil
}

// HistoryRuns — адаптер history.Store к Runs для всех сессий.
func HistoryRuns(st *history.Store) Runs {
	return &historyRuns{st: st}
}

type historyRuns struct {
	st *history.Store
}

func (a *historyRuns) ListRuns(ctx context.Context) ([]Run, error) {
	xs, err := a.st.AllRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("list swarm runs: %w", err)
	}
	out := make([]Run, 0, len(xs))
	for _, x := range xs {
		out = append(out, Run{ID: x.ID, SessionID: x.SessionID, TaskID: x.TaskID, State: string(x.State)})
	}
	return out, nil
}
