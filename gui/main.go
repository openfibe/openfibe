// Команда fibe-gui — настольное приложение OpenFibe (add-gui, design §10): окно
// Wails над тем же ядром, что у fibe. Здесь только подключение окна; ядро и его
// привязки — в internal/app.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openfibe/openfibe/gui/internal/app"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/persistent"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--openfibe-mcp" {
		home, err := os.UserHomeDir()
		if err == nil {
			err = persistent.Bridge(home, os.Stdin, os.Stdout)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "openfibe: check MCP transport and home directory")
			os.Exit(1)
		}
		return
	}
	if appVersion(os.Args[1:], version, os.Stdout) {
		return
	}
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fibe-gui: %v\n", err)
		os.Exit(1)
	}
}

// Dialogs — системные окна выбора для фронтенда.
type Dialogs struct {
	app *application.App
}

// PickDirectory — выбор каталога проекта; "" — пользователь передумал.
func (d *Dialogs) PickDirectory() (string, error) {
	return d.app.Dialog.OpenFile().CanChooseDirectories(true).CanChooseFiles(false).
		SetTitle("Open project").PromptForSingleSelection()
}

// OpenURL открывает внешнюю ссылку в браузере: только http, https и mailto.
func (d *Dialogs) OpenURL(raw string) error {
	u, err := app.ExternalURL(raw)
	if err != nil {
		return err
	}
	return d.app.Browser.OpenURL(u)
}

// Notes — системные уведомления. Без бандла приложения (запуск собранного
// бинарника, go run) macOS их не даёт: тогда они выключены, а окно работает.
type Notes struct {
	svc   *notifications.NotificationService
	ok    atomic.Bool
	asked sync.Once
	allow bool
}

func (n *Notes) ServiceStartup(ctx context.Context, opts application.ServiceOptions) error {
	if err := n.svc.ServiceStartup(ctx, opts); err != nil {
		fmt.Fprintf(os.Stderr, "fibe-gui: notifications are off: %v\n", err)
		return nil
	}
	n.ok.Store(true)
	return nil
}

func (n *Notes) ServiceShutdown() error {
	if !n.ok.Load() {
		return nil
	}
	return n.svc.ServiceShutdown()
}

// send показывает уведомление; разрешение macOS спрашивается при первом.
func (n *Notes) send(note app.Note) error {
	if !n.ok.Load() {
		return nil
	}
	var askErr error
	n.asked.Do(func() { n.allow, askErr = n.svc.RequestNotificationAuthorization() })
	if askErr != nil {
		return fmt.Errorf("ask to show notifications: %w", askErr)
	}
	if !n.allow {
		return errors.New("notifications are not allowed in System Settings")
	}
	return n.svc.SendNotification(notifications.NotificationOptions{ID: note.Key, Title: note.Title, Body: note.Body,
		ThreadID: note.Session, Data: map[string]any{"session": note.Session}})
}

// appMenu — меню без «Close» (⌘W / Ctrl+W): закрытие окна завершило бы приложение
// вместе с идущими ходами, а ⌘W в окне закрывает вкладку и спрашивает об идущем ходе.
func appMenu() *application.Menu {
	menu := application.NewMenu()
	if runtime.GOOS == "darwin" {
		menu.AddRole(application.AppMenu)
	}
	menu.AddRole(application.EditMenu)
	menu.AddRole(application.ViewMenu)
	window := menu.AddSubmenu("Window")
	window.AddRole(application.Minimise)
	window.AddRole(application.Zoom)
	return menu
}

func run() (err error) {
	// Типы данных событий — для генератора привязок и проверки при отправке;
	// до application.New, как требует Wails (init в репозитории запрещён, AGENTS.md §1).
	application.RegisterEvent[json.RawMessage](app.EventChat)
	application.RegisterEvent[string](app.EventOpenChat)
	chatAPI, attachChat := app.NewChatAPI()
	appAPI, attachApp := app.NewAppAPI()
	filesAPI, attachFiles := app.NewFilesAPI()
	runsAPI, attachRuns := app.NewRunsAPI()
	workspaceAPI, attachWorkspace := app.NewWorkspaceAPI()
	settingsAPI, attachSettings := app.NewSettingsAPI()
	var window *application.WebviewWindow
	dialogs := &Dialogs{}
	notes := &Notes{svc: notifications.New()}
	// Окно — раньше ядра: второй запуск завершается здесь, показав первое окно,
	// и sessions.db не открывает.
	var guard quitGuard
	wapp := application.New(application.Options{
		ShouldQuit:  guard.allow,
		Name:        "OpenFibe",
		Description: "OpenFibe desktop app",
		Services: []application.Service{
			application.NewService(chatAPI),
			application.NewService(appAPI),
			application.NewService(filesAPI),
			application.NewService(runsAPI),
			application.NewService(workspaceAPI),
			application.NewService(settingsAPI),
			application.NewService(&app.DiagramAPI{}),
			application.NewService(dialogs),
			application.NewService(notes),
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "dev.openfibe.app",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window != nil {
					window.Restore()
					window.Show()
					window.Focus()
				}
			},
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	dialogs.app = wapp
	wapp.Menu.SetApplicationMenu(appMenu())

	// Программы пользователя ищутся, как в его терминале (design §10).
	home, _ := os.UserHomeDir()
	path := app.ShellPATH(context.Background(), os.Getenv("SHELL"), 5*time.Second, os.Getenv("PATH"), home)
	if err := os.Setenv("PATH", path.Path); err != nil {
		return fmt.Errorf("set PATH: %w", err)
	}
	core, err := app.Open(context.Background(), app.Paths{Version: version, AutomaticMCP: true})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, core.Close()) }()
	globalDir, _ := config.GlobalDir()
	attachChat(core.Chat)
	attachApp(core.Store, path, globalDir)
	attachFiles(core.Store)
	attachRuns(core.Journal, globalDir)
	attachWorkspace(core.Workspace)
	attachSettings(globalDir, core)

	stop := app.Forward(core.Chat, func(raw json.RawMessage) { wapp.Event.Emit(app.EventChat, raw) })
	defer stop()
	stopNotes := app.Notify(core.Chat, app.NotifyDeps{
		Focused: func() bool { return window != nil && window.IsFocused() && !window.IsMinimised() },
		Enabled: func(ctx context.Context) bool { return app.NotificationsOn(ctx, core.Store) },
		Title: func(ctx context.Context, id string) string {
			x, err := core.Store.Session(ctx, id)
			if err != nil {
				return ""
			}
			return x.Title
		},
		Send: notes.send,
		Log:  func(msg string) { fmt.Fprintf(os.Stderr, "fibe-gui: %s\n", msg) },
	})
	defer stopNotes()
	// Щелчок по уведомлению открывает вкладку его диалога.
	notes.svc.OnNotificationResponse(func(r notifications.NotificationResult) {
		id, _ := r.Response.UserInfo["session"].(string)
		if r.Error != nil || id == "" || window == nil {
			return
		}
		window.Restore()
		window.Show()
		window.Focus()
		wapp.Event.Emit(app.EventOpenChat, id)
	})

	// Заголовок окна рисует страница (add-gui 5.10): кнопки окна macOS — поверх
	// её шапки, перетаскивание — по пустому месту шапки (--wails-draggable).
	window = wapp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "OpenFibe",
		Width:     1280,
		Height:    800,
		MinWidth:  900,
		MinHeight: 560,
		URL:       "/",
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBarHiddenInset,
		},
	})
	guard.running = core.Chat.SwarmRunning
	guard.ask = func(answer func(bool)) {
		dialog := wapp.Dialog.Question().SetTitle("Quit OpenFibe?").SetMessage("Quitting will interrupt all running swarms.")
		dialog.AddButton("Keep running").SetAsDefault().SetAsCancel().OnClick(func() { answer(false) })
		dialog.AddButton("Stop all and quit").OnClick(func() { answer(true) })
		dialog.Show()
	}
	guard.shutdown = func() {
		if err := core.Chat.Close(); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}
	guard.quit = wapp.Quit
	window.RegisterHook(events.Common.WindowClosing, func(ev *application.WindowEvent) {
		if !guard.allow() {
			ev.Cancel()
		}
	})
	if err := wapp.Run(); err != nil {
		return fmt.Errorf("run window: %w", err)
	}
	return nil
}

// Окно и меню приложения используют одно подтверждение выхода.
type quitGuard struct {
	running            func() bool
	ask                func(func(bool))
	shutdown           func()
	quit               func()
	pending, confirmed atomic.Bool
}

func (g *quitGuard) allow() bool {
	if g.confirmed.Load() {
		return true
	}
	if g.pending.Load() {
		return false
	}
	if g.running == nil || !g.running() {
		return true
	}
	if g.pending.CompareAndSwap(false, true) {
		g.ask(func(ok bool) {
			if ok {
				go func() { g.shutdown(); g.confirmed.Store(true); g.quit() }()
				return
			}
			g.pending.Store(false)
		})
	}
	return false
}
