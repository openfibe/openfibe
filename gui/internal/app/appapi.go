package app

import (
	"context"
	"encoding/json"
	"os/exec"
)

// AppAPI — методы приложения для фронтенда (привязка Wails): проекты, экран
// окружения, состояние окна.
type AppAPI struct {
	projects  *Projects
	ui        UIStore
	path      PathResult
	globalDir string
}

// NewAppAPI — привязка для окна и функция, подключающая к ней данные (см.
// NewChatAPI): path — PATH, найденный при запуске; globalDir — общий конфиг fibe.
func NewAppAPI() (*AppAPI, func(ui UIStore, path PathResult, globalDir string)) {
	a := &AppAPI{}
	return a, func(ui UIStore, path PathResult, globalDir string) {
		a.projects, a.ui, a.path, a.globalDir = NewProjects(ui), ui, path, globalDir
	}
}

func (a *AppAPI) OpenProject(ctx context.Context, dir string) (Project, error) {
	return a.projects.Open(ctx, dir)
}

// CanCreateRepository — после отказа OpenProject: dir лежит вне git, и окно может
// предложить создать в нём репозиторий.
func (a *AppAPI) CanCreateRepository(ctx context.Context, dir string) (bool, error) {
	return a.projects.CanCreate(ctx, dir)
}

// CreateRepository создаёт репозиторий в dir и открывает его; зовётся только с
// согласия пользователя.
func (a *AppAPI) CreateRepository(ctx context.Context, dir string) (Project, error) {
	return a.projects.Create(ctx, dir)
}

func (a *AppAPI) RecentProjects(ctx context.Context) ([]Project, error) {
	return a.projects.Recent(ctx)
}

// CheckEnv — экран окружения для проекта repo ("" — без проекта).
func (a *AppAPI) CheckEnv(ctx context.Context, repo string) EnvReport {
	r := CheckEnv(ctx, EnvDeps{GlobalDir: a.globalDir, Repo: repo, LookPath: exec.LookPath})
	r.PATH = a.path
	return r
}

// CreateProfiles создаёт общий конфиг из примера; существующий не трогает.
func (a *AppAPI) CreateProfiles() (string, error) { return CreateProfiles(a.globalDir) }

// UIState — состояние окна по ключу; null — нет.
func (a *AppAPI) UIState(ctx context.Context, key string) (json.RawMessage, error) {
	return a.ui.UI(ctx, key)
}

func (a *AppAPI) SetUIState(ctx context.Context, key string, value json.RawMessage) error {
	return a.ui.SetUI(ctx, key, value)
}
