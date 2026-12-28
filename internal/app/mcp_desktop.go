//go:build !server

package app

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/hawawa4/eirin/internal/mcpserver"
	"github.com/hawawa4/eirin/internal/updater"
)

// The MCP server lets coding agents work with the running app (see
// internal/mcpserver). It is off until turned on in Settings → Agents. The
// tools are in mcp_library_desktop.go, mcp_projects_desktop.go and
// mcp_oldsubs_desktop.go; they go through the same App methods as the interface.

const mcpInstructions = `Eirin is an astrophotography library manager. The library is a folder (often on a NAS) of FITS frames and pictures, catalogued by Eirin.
- Frame types: light (single exposures, "subs"), dark, flat, bias, stacked, processed (a finished FITS), image (a finished PNG/JPEG/TIFF).
- The usual path of a target: subs from several nights, then a project (a local folder of links to the subs), then stacking, then processing by the user, then the finished picture saved to the library and perhaps marked public (shown in the user's public gallery).
- list_stack_queue shows what was shot on several recent nights and is ready for a project; list_targets shows the whole library per object, good for finding targets with a lot of exposure and no picture.
- The library can have tens of thousands of frames: start with summarize_frames or list_targets, and only then search_frames.
- Tools that act on frames take either paths, or a filter with expectedCount (get the count from search_frames or summarize_frames first); they refuse if the count differs.
- To clear old subs off the disk (stack them, then delete them): find_old_subs, create_old_subs_projects, stack_projects, check_stacked_subs, delete_stacked_subs. Read clear_old_subs_guide first: it has the whole procedure.
- Rejecting a frame only hides it and can be undone. Deleting can't be undone: say what will go and let the user confirm first.`

// mcpSide is the MCP server's state.
type mcpSide struct {
	mu     sync.Mutex
	server *mcpserver.Server
	err    string // why it isn't listening although it is on

	// Changes agents made that open views haven't been told about yet.
	pendingMu sync.Mutex
	pending   map[string]bool
	timer     *time.Timer

	// batch is the run of stack_projects.
	batch mcpBatch
}

// MCPStatus is the MCP server's state for Settings.
type MCPStatus struct {
	Enabled bool   `json:"enabled"`
	Access  string `json:"access"` // "read", "write" or "delete"
	Running bool   `json:"running"`
	Error   string `json:"error"`
	URL     string `json:"url"`
	// Clients are the agents and how to connect each; empty while off.
	Clients []mcpserver.Client `json:"clients"`
}

// mcpConfigPath is the settings file, next to the database.
func (a *App) mcpConfigPath() string {
	return filepath.Join(filepath.Dir(a.store().DBPath()), mcpserver.FileName)
}

// startMCP starts the server if it is turned on.
func (a *App) startMCP() {
	if err := a.applyMCP(mcpserver.Load(a.mcpConfigPath())); err != nil {
		slog.Error("mcp: start", "err", err)
	}
}

func (a *App) stopMCP() {
	a.mcp.mu.Lock()
	defer a.mcp.mu.Unlock()
	if a.mcp.server != nil {
		a.mcp.server.Stop()
	}
}

func (a *App) applyMCP(cfg mcpserver.Config) error {
	a.mcp.mu.Lock()
	defer a.mcp.mu.Unlock()
	if a.mcp.server == nil {
		if !cfg.Enabled {
			return nil
		}
		a.mcp.server = &mcpserver.Server{
			Registry: a.mcpTools(), Name: mcpserver.ServerName, Version: updater.Current, Instructions: mcpInstructions,
		}
	}
	a.mcp.err = ""
	err := a.mcp.server.Apply(cfg, mcpserver.Port())
	if err != nil {
		a.mcp.err = err.Error()
	}
	return err
}

// mcpTools are all the tools, each with the access it needs.
func (a *App) mcpTools() *mcpserver.Registry {
	r := &mcpserver.Registry{}
	a.addLibraryTools(r)
	a.addProjectTools(r)
	a.addOldSubsTools(r)
	return r
}

// GetMCPStatus returns the MCP server's state.
func (a *App) GetMCPStatus() MCPStatus {
	cfg := mcpserver.Load(a.mcpConfigPath())
	a.mcp.mu.Lock()
	defer a.mcp.mu.Unlock()
	s := MCPStatus{
		Enabled: cfg.Enabled, Access: string(cfg.Access), Error: a.mcp.err,
		Running: a.mcp.server != nil && a.mcp.server.Running(),
		URL:     mcpserver.URL(mcpserver.Port()), Clients: []mcpserver.Client{},
	}
	if cfg.Enabled {
		s.Clients = mcpserver.Clients(s.URL, cfg.Token)
	}
	return s
}

// SetMCP turns the MCP server on or off and sets what agents may do ("read",
// "write" or "delete").
func (a *App) SetMCP(enabled bool, access string) (MCPStatus, error) {
	if err := a.requireWritable(); err != nil {
		return MCPStatus{}, err
	}
	level := mcpserver.Access(access)
	if !level.Valid() {
		return MCPStatus{}, fmt.Errorf("unknown access %q", access)
	}
	cfg := mcpserver.Load(a.mcpConfigPath())
	cfg.Enabled, cfg.Access = enabled, level
	if cfg.Token == "" {
		cfg.Token = mcpserver.NewToken()
	}
	return a.saveMCP(cfg)
}

// ResetMCPToken replaces the token: agents set up before must be set up again.
func (a *App) ResetMCPToken() (MCPStatus, error) {
	if err := a.requireWritable(); err != nil {
		return MCPStatus{}, err
	}
	cfg := mcpserver.Load(a.mcpConfigPath())
	cfg.Token = mcpserver.NewToken()
	return a.saveMCP(cfg)
}

func (a *App) saveMCP(cfg mcpserver.Config) (MCPStatus, error) {
	if err := mcpserver.Save(a.mcpConfigPath(), cfg); err != nil {
		return a.GetMCPStatus(), err
	}
	_ = a.applyMCP(cfg) // a failure to listen is in the status
	return a.GetMCPStatus(), nil
}

// SetUpClaudeCode adds Eirin to the user's Claude Code.
func (a *App) SetUpClaudeCode() error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	cfg := mcpserver.Load(a.mcpConfigPath())
	if !cfg.Enabled {
		return fmt.Errorf("turn agent access on first")
	}
	return mcpserver.SetUpClaudeCode(context.Background(), mcpserver.FindClaude(), mcpserver.URL(mcpserver.Port()), cfg.Token)
}

// Events telling open views to reload.
const (
	eventLibrary  = "library:updated"
	eventPublic   = "library:public-changed"
	eventProjects = "projects:updated"
)

// mcpNotifyDelay gathers a run of changes into one reload: a big library
// takes a moment to load.
const mcpNotifyDelay = 700 * time.Millisecond

// mcpChanged tells the open views, shortly, that an agent changed something.
func (a *App) mcpChanged(events ...string) {
	m := &a.mcp
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	if m.pending == nil {
		m.pending = map[string]bool{}
	}
	for _, e := range events {
		m.pending[e] = true
	}
	if m.timer != nil {
		m.timer.Stop()
	}
	m.timer = time.AfterFunc(mcpNotifyDelay, func() {
		m.pendingMu.Lock()
		events := m.pending
		m.pending = nil
		m.pendingMu.Unlock()
		for e := range events {
			a.emitEvent(e, nil)
		}
	})
}

// mcpTool registers a tool that only reads.
func mcpTool[In any](r *mcpserver.Registry, name, title, desc string, f func(ctx context.Context, in In) (any, error)) {
	mcpserver.Add(r, mcpserver.Tool{Name: name, Title: title, Description: desc, Need: mcpserver.AccessRead}, f)
}

// mcpChange registers a tool that changes something: it needs level need, is
// logged, and the views named by events are told, even if it failed halfway.
func mcpChange[In any](a *App, r *mcpserver.Registry, need mcpserver.Access, events []string, name, title, desc string, f func(ctx context.Context, in In) (any, error)) {
	mcpserver.Add(r, mcpserver.Tool{Name: name, Title: title, Description: desc, Need: need}, func(ctx context.Context, in In) (any, error) {
		if err := a.requireWritable(); err != nil {
			return nil, err
		}
		out, err := f(ctx, in)
		slog.Info("mcp: change by an agent", "tool", name, "err", err)
		a.mcpChanged(events...)
		return out, err
	})
}
