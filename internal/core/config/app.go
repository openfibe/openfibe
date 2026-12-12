package config

// Настройки приложения (спека app-settings «Где живут настройки»): отдельно от
// конфига fibe, в app.yaml рядом с общим конфигом. fibe их не читает.

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// AppSettings — настройки самого приложения.
type AppSettings struct {
	// Orchestrator — профиль оркестратора новых диалогов; "" — default_local.
	// Оркестратор режима (modes.<режим>.orchestrator) важнее.
	Orchestrator string `yaml:"orchestrator,omitempty"`
}

// AppPath — файл настроек приложения в globalDir.
func AppPath(globalDir string) string { return filepath.Join(globalDir, "app.yaml") }

func parseApp(path string, data []byte) (AppSettings, error) {
	var s AppSettings
	if err := yaml.Unmarshal(data, &s); err != nil {
		return AppSettings{}, fmt.Errorf("load app settings %s: %w", path, err)
	}
	return s, nil
}

// LoadApp читает настройки приложения; нет файла — пустые настройки.
func LoadApp(globalDir string) (AppSettings, File, error) {
	f, err := ReadFile(AppPath(globalDir))
	if err != nil {
		return AppSettings{}, f, err
	}
	s, err := parseApp(f.Path, f.Data)
	return s, f, err
}

// SaveApp правит настройки приложения, если версия файла — base.
func SaveApp(globalDir, base string, edits []Edit) (File, error) {
	path := AppPath(globalDir)
	return SaveYAML(path, base, edits, func(data []byte) error {
		_, err := parseApp(path, data)
		return err
	})
}

// DeleteProfile удаляет профиль name из слоя (repo — слой репозитория), если
// собранный конфиг его нигде прямо не называет (Config.Uses).
func DeleteProfile(globalDir, repoDir string, repo bool, base, name string) (File, error) {
	cfg, err := Load(globalDir, repoDir)
	if err != nil {
		return File{}, err
	}
	if uses := cfg.Uses(name); len(uses) > 0 {
		return File{}, fmt.Errorf("delete profile %s: it is used by %s; choose another profile there first", name, strings.Join(uses, ", "))
	}
	path := GlobalPath(globalDir)
	if repo {
		path = RepoPath(repoDir)
	}
	f, err := ReadFile(path)
	if err != nil {
		return File{}, err
	}
	var doc struct {
		Profiles map[string]any `yaml:"profiles"`
	}
	if yaml.Unmarshal(f.Data, &doc) != nil {
		return File{}, fmt.Errorf("delete profile %s: %s cannot be read", name, path)
	}
	if _, ok := doc.Profiles[name]; !ok {
		return File{}, errors.New("delete profile " + name + ": it is not in " + path)
	}
	return Save(globalDir, repoDir, repo, base, []Edit{{Key: []string{"profiles", name}, Delete: true}})
}
