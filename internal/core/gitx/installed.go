package gitx

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/openfibe/openfibe/internal/core/proc"
)

// ErrNotInstalled — программы git на машине нет.
var ErrNotInstalled = errors.New("git is not installed")

// stubGit — на macOS этот файл есть всегда: без инструментов разработчика он только
// открывает системное окно установки, поэтому запускать его для проверки нельзя.
const stubGit = "/usr/bin/git"

// Installed сообщает, что git можно запускать; иначе — ErrNotInstalled.
func Installed() error {
	path, err := exec.LookPath("git")
	if err != nil {
		return ErrNotInstalled
	}
	if runtime.GOOS != "darwin" || path != stubGit {
		return nil
	}
	if stubReady([]string{
		os.Getenv("DEVELOPER_DIR"),
		"/var/db/xcode_select_link",
		"/Library/Developer/CommandLineTools",
		"/Applications/Xcode.app/Contents/Developer",
	}, askXcodeSelect) {
		return nil
	}
	return ErrNotInstalled
}

// stubReady — за заглушкой стоит настоящий git: он лежит в одном из каталогов
// инструментов dirs или каталог знает ask. Каталоги — первыми: Installed зовётся перед
// каждым вызовом git, и лишний процесс был бы заметен.
func stubReady(dirs []string, ask func() bool) bool {
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if info, err := os.Stat(filepath.Join(d, "usr", "bin", "git")); err == nil && !info.IsDir() {
			return true
		}
	}
	return ask()
}

// askXcodeSelect — выбран ли каталог инструментов: xcode-select -p окна не открывает.
func askXcodeSelect() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := proc.Run(ctx, "/", nil, nil, time.Second, "/usr/bin/xcode-select", "-p")
	return err == nil
}
