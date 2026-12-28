package app

import (
	"context"
	"net/http"
	"sync/atomic"

	"github.com/hawawa4/eirin/internal/fits"
	"github.com/hawawa4/eirin/internal/previews"
	"github.com/hawawa4/eirin/internal/store"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type App struct {
	wails *application.App
	// db holds the current store. The server viewer swaps it whenever it loads
	// a new library snapshot, so always read it through store().
	db      atomic.Pointer[store.Store]
	indexer appIndexer
	server  *http.Server
	imports importJob
	// stacks is the stacking job (project stacks and per-night stacks).
	stacks stackJob
	// checks is the projects' frame check queue (see projectcheck.go).
	checks checkJob
	// autoAnalysis analyzes the library in the background (autoanalyze.go).
	autoAnalysis autoAnalysisJob
	// previews caches Blink previews across calls (see fits.PreviewCache).
	previews fits.PreviewCache
	// images renders and caches the display images served on PreviewRoute
	// (Sky Atlas, Slideshow, server viewer). Nil until startup.
	images atomic.Pointer[previews.Service]
	// scopeSizes and frameSizes cache image sizes for the Coverage view, by
	// telescope and by path.
	scopeSizes sizeCache
	frameSizes sizeCache
	// snapshots is the build-specific half of the library snapshot: the
	// publisher on the desktop, the loader on the server.
	snapshots snapshotSide
	// updates is the in-app updater state (empty in server builds).
	updates updateSide
	// mcp is the server coding agents connect to (empty in server builds).
	mcp mcpSide
}

func NewApp() *App {
	return &App{}
}

// store returns the current store, or nil before startup.
func (a *App) store() *store.Store {
	return a.db.Load()
}

func (a *App) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	a.wails = application.Get()
	if err := a.startup(); err != nil {
		return err
	}
	a.startServer()
	return nil
}

func (a *App) ServiceShutdown() error {
	a.CancelIndex()
	a.stopServer()
	a.shutdown()
	if st := a.store(); st != nil {
		_ = st.Close()
	}
	return nil
}

// emitEvent emits a Wails custom event. It is a no-op when the Wails app is
// not wired up (unit tests construct App without it).
func (a *App) emitEvent(name string, data any) {
	if a.wails == nil {
		return
	}
	a.wails.Event.EmitEvent(&application.CustomEvent{Name: name, Data: data})
}
