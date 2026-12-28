//go:build !server

package main

import (
	"embed"
	"io/fs"
	"log/slog"
	"path/filepath"

	"github.com/hawawa4/eirin/internal/app"
	"github.com/hawawa4/eirin/internal/store"
	"github.com/hawawa4/eirin/internal/windowstate"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var desktopAssets embed.FS

// assets is the app's frontend (frontend/dist).
func assets() fs.FS { return desktopAssets }

// services are the Go services the frontend can call: the whole app.
func services(a *app.App) []application.Service {
	return []application.Service{application.NewService(a)}
}

// openWindow opens the main window as it was left: maximised the first time.
func openWindow(wailsApp *application.App, opts application.WebviewWindowOptions) {
	path := filepath.Join(filepath.Dir(store.DefaultPath()), windowstate.FileName)
	st := windowstate.Load(path)
	opts.Width, opts.Height = st.Width, st.Height
	if st.Maximised {
		opts.StartState = application.WindowStateMaximised
	}
	w := wailsApp.Window.NewWithOptions(opts)
	// A hook runs before the window is torn down, while it can still be asked.
	w.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		if w.IsFullscreen() || w.IsMinimised() {
			return
		}
		width, height := w.Size()
		now := windowstate.State{Maximised: w.IsMaximised(), Width: width, Height: height}
		if err := windowstate.Save(path, now); err != nil {
			slog.Warn("window state: save", "err", err)
		}
	})
}
