package codex

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// appCodex — codex внутри каталога приложений macOS: ChatGPT приносит его с
// собой, но в PATH не кладёт.
const appCodex = "ChatGPT.app/Contents/Resources/codex-cli/bin/codex"

// location — найденная программа и команда входа для неё.
type location struct{ path, login string }

// Find возвращает путь к codex: program как есть; без неё — из PATH, а на macOS
// затем из приложения ChatGPT. Другого поиска codex в OpenFibe нет.
func Find(program string) (string, error) {
	where, err := find(program, appDirs())
	return where.path, err
}

func appDirs() []string {
	if runtime.GOOS != "darwin" {
		return nil
	}
	dirs := []string{"/Applications"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "Applications"))
	}
	return dirs
}

func find(program string, apps []string) (location, error) {
	name := program
	if name == "" {
		name = "codex"
	}
	if path, err := exec.LookPath(name); err == nil {
		return location{path, "codex login"}, nil
	}
	if program == "" {
		for _, dir := range apps {
			if path, err := exec.LookPath(filepath.Join(dir, appCodex)); err == nil {
				return location{path, path + " login"}, nil
			}
		}
		return location{}, errors.New("codex is not installed or not on PATH: install the ChatGPT app or Codex CLI, https://github.com/openai/codex")
	}
	return location{}, fmt.Errorf("%s is not installed or not on PATH", name)
}
