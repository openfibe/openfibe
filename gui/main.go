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

	"github.com/openfibe/openfibe/gui/internal/app"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func init() {
	// Тип данных события для генератора привязок и проверки при отправке.
	application.RegisterEvent[json.RawMessage](app.EventChat)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fibe-gui: %v\n", err)
		os.Exit(1)
	}
}

func run() (err error) {
	core, err := app.Open(context.Background(), app.Paths{})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, core.Close()) }()

	wapp := application.New(application.Options{
		Name:        "OpenFibe",
		Description: "OpenFibe desktop app",
		Services: []application.Service{
			application.NewService(app.NewChatAPI(core.Chat)),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	stop := app.Forward(core.Chat, func(raw json.RawMessage) { wapp.Event.Emit(app.EventChat, raw) })
	defer stop()

	wapp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "OpenFibe",
		Width:  1280,
		Height: 800,
		URL:    "/",
	})
	if err := wapp.Run(); err != nil {
		return fmt.Errorf("run window: %w", err)
	}
	return nil
}
