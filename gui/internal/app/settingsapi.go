package app

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/stand"
)

// SettingsAPI — экран настроек (привязка Wails): общий конфиг fibe, конфиг
// репозитория и настройки приложения (add-gui 5.8, спека app-settings).
type SettingsAPI struct {
	globalDir string
	stand     *stand.Client
}

// Settings — всё, что показывает экран настроек.
type Settings struct {
	Config   config.Description
	App      config.AppSettings
	AppFile  config.File
	AppError string // app.yaml не разбирается
	// Uses — профиль → где собранный конфиг его называет (пусто — нигде).
	Uses map[string][]string
}

// NewSettingsAPI — привязка для окна и функция, задающая каталог конфига fibe.
func NewSettingsAPI() (*SettingsAPI, func(globalDir string)) {
	a := &SettingsAPI{stand: stand.NewClient(&http.Client{Timeout: 10 * time.Second})}
	return a, func(globalDir string) { a.globalDir = globalDir }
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
			s.Uses[name] = cfg.Uses(name)
		}
	}
	return s
}

// Save правит слой конфига (repoLayer — .fibe/profiles.yaml проекта), если его
// версия — base. Устаревшая версия — ошибка config.ErrChanged.
func (a *SettingsAPI) Save(repo string, repoLayer bool, base string, edits []config.Edit) error {
	_, err := config.Save(a.globalDir, repo, repoLayer, base, edits)
	return err
}

// DeleteProfile удаляет незанятый профиль из слоя.
func (a *SettingsAPI) DeleteProfile(repo string, repoLayer bool, base, name string) error {
	_, err := config.DeleteProfile(a.globalDir, repo, repoLayer, base, name)
	return err
}

// SaveApp правит настройки приложения (app.yaml).
func (a *SettingsAPI) SaveApp(base string, edits []config.Edit) error {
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
	return a.stand.Check(ctx, p), nil
}
