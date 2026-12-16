package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/store"
)

// recentKey — ключ состояния окна со списком недавних проектов.
const recentKey = "recent_projects"

// maxRecent — сколько недавних проектов помнит приложение.
const maxRecent = 10

// Project — открытый проект: каталог внутри рабочей копии git.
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

// Open проверяет, что dir — каталог внутри рабочей копии git, и ставит его
// первым в недавние. Каталог вне git — отказ с причиной, в нём ничего не создаётся.
func (p *Projects) Open(ctx context.Context, dir string) (Project, error) {
	root, err := store.RepoKey(dir)
	if err != nil {
		return Project{}, fmt.Errorf("open project: %w", err)
	}
	res, err := gitx.Run(ctx, root, nil, nil, "rev-parse", "--is-inside-work-tree")
	if why := gitRefusal(res.Stderr); res.ExitCode > 0 && why != "" {
		return Project{}, fmt.Errorf("open project %s: %s", root, why)
	}
	if res.ExitCode > 0 || (err == nil && strings.TrimSpace(string(res.Stdout)) != "true") {
		return Project{}, fmt.Errorf("open project: not a git repository: %s", root)
	}
	if err != nil {
		return Project{}, fmt.Errorf("open project %s: %w", root, err)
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

// gitRefusal — причина, по которой git не принял каталог: первая строка его ответа
// (чужой владелец, «голый» репозиторий); "" — каталог просто не репозиторий.
func gitRefusal(stderr []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(stderr)), "\n")
	if strings.Contains(line, "not a git repository") {
		return ""
	}
	return strings.TrimPrefix(line, "fatal: ")
}

// CanCreate сообщает, что dir лежит вне git и в нём можно создать репозиторий.
func (p *Projects) CanCreate(ctx context.Context, dir string) (bool, error) {
	root, err := store.RepoKey(dir)
	if err != nil {
		return false, err
	}
	return gitx.CanInit(ctx, root)
}

// Create создаёт в dir репозиторий с пустым первым коммитом и открывает его.
func (p *Projects) Create(ctx context.Context, dir string) (Project, error) {
	root, err := store.RepoKey(dir)
	if err != nil {
		return Project{}, fmt.Errorf("create repository: %w", err)
	}
	if err := gitx.Init(ctx, root); err != nil {
		return Project{}, err
	}
	return p.Open(ctx, root)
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
