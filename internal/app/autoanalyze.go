package app

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/hawawa4/eirin/internal/fits"
	"github.com/hawawa4/eirin/internal/indexer"
	"github.com/hawawa4/eirin/internal/store"
)

// Background analysis: the desktop app analyzes the library's frames that
// have no Siril metrics yet on its own (autoanalyze_desktop.go), newest
// first, one at a time and only while nothing else uses Siril, so frame
// checks, the stack queue and Coverage have measured positions without the
// user starting an analysis. This file holds what both builds share.

// Auto analysis phases.
const (
	AutoPhaseIdle      = "idle"
	AutoPhaseLocating  = "locating"  // filling in header pointings
	AutoPhaseAnalyzing = "analyzing" // running Siril on a frame
	AutoPhaseWaiting   = "waiting"   // something else is using Siril or the library
)

// AutoAnalysisStatus is the background analysis state, emitted as
// "autoanalysis:progress".
type AutoAnalysisStatus struct {
	Enabled bool   `json:"enabled"`
	Phase   string `json:"phase"`
	// Total frames to analyze in this pass, Done so far, Errors among them.
	Total  int `json:"total"`
	Done   int `json:"done"`
	Errors int `json:"errors"`
	// Current is the file name being analyzed; WaitingFor what it waits for.
	Current    string `json:"current"`
	WaitingFor string `json:"waitingFor"`
	// Error is why the last pass couldn't run (no Siril, unreadable library).
	Error string `json:"error"`
	// LastRun is when the last pass ended (RFC 3339, "" = not yet).
	LastRun string `json:"lastRun"`
}

// autoAnalysisJob is the background analysis worker's state.
type autoAnalysisJob struct {
	mu     sync.Mutex
	wakeCh chan struct{}      // nil until the worker starts (never on the server)
	stop   context.CancelFunc // stops the worker
	cancel context.CancelFunc // cancels the current pass
	status AutoAnalysisStatus
	// failed are frames whose analysis failed in a way worth retrying
	// (timeout…), skipped until the app restarts so they don't eat every pass.
	failed map[string]bool
}

// wake asks the worker for a pass now (no-op if it isn't running).
func (j *autoAnalysisJob) wake() {
	j.mu.Lock()
	ch := j.wakeCh
	j.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default: // a pass is already pending
	}
}

// autoAnalyzeEnabled reports whether background analysis is on (default).
func (a *App) autoAnalyzeEnabled() bool {
	v, _ := a.store().Get(store.KeyAutoAnalyze)
	return v != "false"
}

// GetAutoAnalysisStatus returns the background analysis state.
func (a *App) GetAutoAnalysisStatus() AutoAnalysisStatus {
	j := &a.autoAnalysis
	j.mu.Lock()
	s := j.status
	j.mu.Unlock()
	if s.Phase == "" {
		s.Phase = AutoPhaseIdle
	}
	s.Enabled = a.autoAnalyzeEnabled()
	return s
}

// SetAutoAnalysis turns background analysis on or off. Off stops the frame
// being analyzed; on starts a pass.
func (a *App) SetAutoAnalysis(enabled bool) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	v := "true"
	if !enabled {
		v = "false"
	}
	if err := a.store().Set(store.KeyAutoAnalyze, v); err != nil {
		return err
	}
	j := &a.autoAnalysis
	if enabled {
		j.wake()
	} else {
		j.mu.Lock()
		if j.cancel != nil {
			j.cancel()
		}
		j.mu.Unlock()
	}
	a.emitAutoAnalysis(nil)
	return nil
}

// RunAutoAnalysisNow starts a background pass now instead of at the next
// scheduled one.
func (a *App) RunAutoAnalysisNow() error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	a.autoAnalysis.wake()
	return nil
}

// emitAutoAnalysis applies update (if any) to the status and emits it.
func (a *App) emitAutoAnalysis(update func(*AutoAnalysisStatus)) {
	j := &a.autoAnalysis
	if update != nil {
		j.mu.Lock()
		update(&j.status)
		j.mu.Unlock()
	}
	a.emitEvent("autoanalysis:progress", a.GetAutoAnalysisStatus())
}

// backfillPointing fills in the header pointing (RA/DEC) of the frames under
// root that have no position, once per library: frames indexed before the
// indexer kept it. Header reads are cheap, so this places every light long
// before Siril gets to it. It reports whether it ran to the end.
func (a *App) backfillPointing(ctx context.Context, root string) bool {
	if v, _ := a.store().Get(store.KeyPointingBackfilled); v == root {
		return true
	}
	frames, err := a.store().GetUnplacedFrames(root)
	if err != nil {
		slog.Warn("pointing backfill: list", "err", err)
		return false
	}
	placed := 0
	for i, f := range frames {
		if ctx.Err() != nil {
			return false
		}
		if i%200 == 0 {
			a.emitAutoAnalysis(func(s *AutoAnalysisStatus) {
				s.Phase, s.Total, s.Done, s.Current = AutoPhaseLocating, len(frames), i, ""
			})
		}
		if indexer.IsRasterFile(f.NasPath) {
			continue
		}
		hdr, err := fits.ReadFITSHeader(f.NasPath)
		if err != nil {
			continue
		}
		var pos store.Frame
		headerPosition(&pos, hdr)
		if pos.RA == nil {
			continue
		}
		if err := a.store().SetPointing(f.NasPath, *pos.RA, *pos.Dec); err != nil {
			slog.Warn("pointing backfill: store", "path", f.NasPath, "err", err)
			continue
		}
		placed++
	}
	slog.Info("pointing backfill: done", "frames", len(frames), "placed", placed)
	if err := a.store().Set(store.KeyPointingBackfilled, root); err != nil {
		slog.Warn("pointing backfill: remember", "err", err)
	}
	if placed > 0 {
		a.emitEvent("library:updated", nil)
	}
	return true
}

// finishAutoPass marks the pass over at now.
func (a *App) finishAutoPass(errMsg string) {
	a.emitAutoAnalysis(func(s *AutoAnalysisStatus) {
		s.Phase, s.Current, s.WaitingFor, s.Error = AutoPhaseIdle, "", "", errMsg
		s.LastRun = time.Now().UTC().Format(time.RFC3339)
	})
}
