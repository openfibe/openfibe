package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	"github.com/openfibe/openfibe/internal/core/files"
)

// EditorKey — ключ ui_state с программой внешнего редактора; пусто — системный.
const EditorKey = "editor"

// FilesAPI — файлы проекта для просмотрщика (привязка Wails): только чтение
// и запуск внешнего редактора.
type FilesAPI struct {
	ui       UIStore
	goos     string
	lookPath func(string) (string, error)
	start    func(name string, args []string) error
}

// NewFilesAPI — привязка для окна и функция, подключающая к ней хранилище настроек.
func NewFilesAPI() (*FilesAPI, func(ui UIStore)) {
	a := &FilesAPI{goos: runtime.GOOS, lookPath: exec.LookPath, start: startDetached}
	return a, func(ui UIStore) { a.ui = ui }
}

func (a *FilesAPI) List(ctx context.Context, root, dir string, ignored bool) (files.Listing, error) {
	return files.List(ctx, root, dir, ignored)
}

func (a *FilesAPI) Read(ctx context.Context, root, rel string) (files.Content, error) {
	return files.Read(ctx, root, rel)
}

func (a *FilesAPI) Version(root, rel string) (string, error) { return files.Version(root, rel) }

func (a *FilesAPI) Grep(ctx context.Context, root, query string, caseSensitive bool) (files.Matches, error) {
	return files.Grep(ctx, root, query, caseSensitive)
}

// Image — картинка проекта для отрисованного документа.
func (a *FilesAPI) Image(root, rel string) (files.ImageData, error) { return files.Image(root, rel) }

// OpenInEditor открывает файл проекта во внешнем редакторе пользователя.
func (a *FilesAPI) OpenInEditor(ctx context.Context, root, rel string) error {
	p, err := files.Path(root, rel)
	if err != nil {
		return fmt.Errorf("open in editor: %w", err)
	}
	var editor string
	if raw, err := a.ui.UI(ctx, EditorKey); err == nil && raw != nil {
		_ = json.Unmarshal(raw, &editor)
	}
	name, args := EditorCommand(editor, a.goos, p)
	prog, err := a.lookPath(name)
	if err != nil {
		return fmt.Errorf("open in editor: editor %q not found", name)
	}
	if err := a.start(prog, args); err != nil {
		return fmt.Errorf("open in editor: %w", err)
	}
	return nil
}

// EditorCommand — чем открыть файл path: программой editor (имя или путь, без
// аргументов) или, если она не задана, системным редактором текста.
func EditorCommand(editor, goos, path string) (string, []string) {
	if e := strings.TrimSpace(editor); e != "" {
		return e, []string{path}
	}
	if goos == "darwin" {
		return "open", []string{"-t", path}
	}
	return "xdg-open", []string{path}
}

// startDetached запускает редактор в своей группе процессов и не ждёт его:
// редактор живёт дольше вызова и не уходит вместе с окном.
func startDetached(name string, args []string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
