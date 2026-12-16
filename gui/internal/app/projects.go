package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/store"
)

// recentKey — ключ состояния окна со списком недавних проектов.
const recentKey = "recent_projects"

// maxRecent — сколько недавних проектов помнит приложение.
const maxRecent = 10

// Project — открытый проект: любой каталог пользователя.
type Project struct {
	Root string // ключ репозитория fibe: абсолютный путь без ссылок
	Name string
}

// UIStore — состояние окна по ключу (history.Store).
type UIStore interface {
	UI(ctx context.Context, key string) (json.RawMessage, error)
	SetUI(ctx context.Context, key string, value json.RawMessage) error
}

// Projects — открытие проектов и список недавних.
type Projects struct {
	ui UIStore
}

// NewProjects помнит недавние проекты в ui.
func NewProjects(ui UIStore) *Projects { return &Projects{ui: ui} }

var _ UIStore = (*history.Store)(nil)

// Open открывает каталог dir, в репозитории git или вне его, и ставит его первым в
// недавние. Повреждённый, чужой и «голый» репозиторий — отказ; в dir ничего не создаётся.
func (p *Projects) Open(ctx context.Context, dir string) (Project, error) {
	root, err := store.RepoKey(dir)
	if err != nil {
		return Project{}, fmt.Errorf("open project: %w", err)
	}
	// Репозиторий диалогу не нужен; отказ — только если git не может его прочитать.
	if _, err := gitx.StateOf(ctx, root); err != nil {
		return Project{}, fmt.Errorf("open project: %w", err)
	}
	x := Project{Root: root, Name: filepath.Base(root)}
	recent, err := p.roots(ctx)
	if err != nil {
		return Project{}, err
	}
	next := []string{root}
	for _, r := range recent {
		if r != root && len(next) < maxRecent {
			next = append(next, r)
		}
	}
	raw, _ := json.Marshal(next)
	if err := p.ui.SetUI(ctx, recentKey, raw); err != nil {
		return Project{}, fmt.Errorf("open project: %w", err)
	}
	return x, nil
}

// Recent — недавние проекты, последний открытый первым.
func (p *Projects) Recent(ctx context.Context) ([]Project, error) {
	roots, err := p.roots(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Project, 0, len(roots))
	for _, r := range roots {
		out = append(out, Project{Root: r, Name: filepath.Base(r)})
	}
	return out, nil
}

func (p *Projects) roots(ctx context.Context) ([]string, error) {
	raw, err := p.ui.UI(ctx, recentKey)
	if err != nil || raw == nil {
		return nil, err
	}
	var roots []string
	if err := json.Unmarshal(raw, &roots); err != nil {
		return nil, fmt.Errorf("read recent projects: %w", err)
	}
	return roots, nil
}
