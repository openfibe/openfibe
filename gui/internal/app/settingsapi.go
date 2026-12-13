package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/stand"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// SettingsAPI — экран настроек (привязка Wails): общий конфиг fibe, конфиг
// репозитория и настройки приложения (add-gui 5.8, спека app-settings).
type SettingsAPI struct {
	// mu — записи по очереди: сверка версии и rename двух вызовов окна не
	// перемешиваются, второй получает config.ErrChanged.
	mu        sync.Mutex
	globalDir string
	core      *Core // nil — без данных приложения (тесты конфига)
	stand     *stand.Client
}

// Settings — всё, что показывает экран настроек.
type Settings struct {
	Config   config.Description
	App      config.AppSettings
	AppFile  config.File
	AppError string // app.yaml не разбирается
	// Uses — профиль → где его называют собранный конфиг и его слой (пусто — нигде).
	Uses map[string][]string
	// Toolchain — набор инструментов проекта («node (manifest package.json)»);
	// ToolchainError — почему набора нет. Оба пусты без проекта (swarm-any-language).
	Toolchain      string
	ToolchainError string
}

// NewSettingsAPI — привязка для окна и функция, задающая каталог конфига fibe и ядро.
func NewSettingsAPI() (*SettingsAPI, func(globalDir string, core *Core)) {
	a := &SettingsAPI{stand: stand.NewClient(&http.Client{Timeout: 10 * time.Second})}
	return a, func(globalDir string, core *Core) { a.globalDir, a.core = globalDir, core }
}

// Load описывает конфиг для repo ("" — без проекта). Ошибки — в полях, не отказом:
// экран открывается и с битым файлом.
func (a *SettingsAPI) Load(repo string) Settings {
	s := Settings{Config: config.Describe(a.globalDir, repo), Uses: map[string][]string{}}
	var err error
	if s.App, s.AppFile, err = config.LoadApp(a.globalDir); err != nil {
		s.AppError = err.Error()
	}
	if cfg := s.Config.Effective; cfg != nil {
		for name := range cfg.Profiles {
			s.Uses[name] = s.Config.Uses(name)
		}
	}
	if repo != "" {
		// Несколько подпроектов — их список (swarm-subprojects).
		var pe *toolchain.ProjectsError
		if tc, err := toolchain.Resolve(context.Background(), repo, s.Config.Effective); errors.As(err, &pe) {
			s.Toolchain = toolchain.Summary(pe.Projects)
		} else if err != nil {
			s.ToolchainError = err.Error()
		} else {
			s.Toolchain = tc.Describe()
		}
	}
	return s
}

// Save правит слой конфига (repoLayer — .fibe/profiles.yaml проекта), если его
// версия — base. Устаревшая версия — ошибка config.ErrChanged.
func (a *SettingsAPI) Save(repo string, repoLayer bool, base string, edits []config.Edit) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := config.Save(a.globalDir, repo, repoLayer, base, edits)
	return err
}

// DeleteProfile удаляет незанятый профиль из слоя.
func (a *SettingsAPI) DeleteProfile(repo string, repoLayer bool, base, name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := config.DeleteProfile(a.globalDir, repo, repoLayer, base, name)
	return err
}

// SaveApp правит настройки приложения (app.yaml).
func (a *SettingsAPI) SaveApp(base string, edits []config.Edit) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err := config.SaveApp(a.globalDir, base, edits)
	return err
}

// ServerModels — модели, которые называет локальный сервер по адресу baseURL.
func (a *SettingsAPI) ServerModels(ctx context.Context, baseURL string) ([]string, error) {
	return a.stand.ListModels(ctx, baseURL)
}

// Check проверяет профиль name собранного конфига без платного вызова.
func (a *SettingsAPI) Check(ctx context.Context, repo, name string) (stand.Check, error) {
	cfg, err := config.Load(a.globalDir, repo)
	if err != nil {
		return stand.Check{}, fmt.Errorf("check profile %s: %w", name, err)
	}
	p, ok := cfg.Profiles[name]
	if !ok {
		return stand.Check{}, fmt.Errorf("check profile %s: no such profile", name)
	}
	// Чужой закоммиченный конфиг не решает, куда идёт запрос (решение 68).
	if err := run.CheckRepoTrust(ctx, cfg); err != nil {
		return stand.Check{}, fmt.Errorf("check profile %s: %w", name, err)
	}
	return a.stand.Check(ctx, p), nil
}

// Skills — скиллы проекта repo с источником, предупреждениями и командами
// шелл-вставок; разрешение вставок действует только у глобальных (skills.Discover).
func (a *SettingsAPI) Skills(repo string) (*skills.Catalog, error) {
	cfg, err := config.Load(a.globalDir, repo)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	home := ""
	if a.core != nil {
		home = a.core.Paths.Home
	}
	c, err := skills.Discover(skills.DefaultRoots(home, repo), cfg.Skills.AllowShell)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	return c, nil
}

// DataPath — файл или каталог данных и его размер.
type DataPath struct {
	Path  string
	Bytes int64
}

// DataInfo — где лежат данные приложения и сколько занимают.
type DataInfo struct {
	Sessions  DataPath // история диалогов
	Snapshots DataPath // снимки всех проектов
	Journal   DataPath // журнал fibe: удаление данных проекта его не трогает
	Project   chat.ProjectData
}

// Data описывает данные приложения; repo "" — без проекта.
func (a *SettingsAPI) Data(ctx context.Context, repo string) (DataInfo, error) {
	if a.core == nil {
		return DataInfo{}, errors.New("app data: the core is not open")
	}
	p := a.core.Paths
	d := DataInfo{Sessions: measure(p.Sessions), Snapshots: measure(p.Snapshots), Journal: measure(p.Journal)}
	if repo != "" {
		var err error
		if d.Project, err = a.core.Chat.ProjectData(ctx, repo); err != nil {
			return DataInfo{}, err
		}
	}
	return d, nil
}

// DeleteProjectData удаляет диалоги и снимки проекта repo.
func (a *SettingsAPI) DeleteProjectData(ctx context.Context, repo string) error {
	if a.core == nil {
		return errors.New("delete project data: the core is not open")
	}
	return a.core.Chat.DeleteProject(ctx, repo)
}

// CheckEditor проверяет, что программа внешнего редактора есть (пусто — системная).
func (a *SettingsAPI) CheckEditor(editor string) error {
	name, _ := EditorCommand(editor, runtime.GOOS, "")
	if _, err := exec.LookPath(name); err != nil {
		return fmt.Errorf("editor %q not found", name)
	}
	return nil
}

// measure — путь и размер файла или каталога (с файлами SQLite рядом: -wal, -shm);
// чего нет — 0.
func measure(path string) DataPath {
	d := DataPath{Path: path}
	if path == "" {
		return d
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		_ = filepath.WalkDir(p, func(_ string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.Type().IsRegular() {
				if info, err := e.Info(); err == nil {
					d.Bytes += info.Size()
				}
			}
			return nil
		})
	}
	return d
}
