//go:build !server

package app

import (
	"context"
	"time"

	"github.com/hawawa4/eirin/internal/indexer"
	sirilpkg "github.com/hawawa4/eirin/internal/siril"
)

const (
	// autoAnalysisDelay is how long after startup the first pass starts,
	// so it doesn't compete with the app's own start.
	autoAnalysisDelay = 30 * time.Second
	// autoAnalysisEvery is how often the library is looked at again even when
	// nothing woke the worker (indexing and imports wake it straight away).
	autoAnalysisEvery = 30 * time.Minute
	// autoAnalysisPoll is how often a waiting pass looks again.
	autoAnalysisPoll = 3 * time.Second
	// autoAnalysisRefresh is how often a pass tells the Library to reload.
	autoAnalysisRefresh = 2 * time.Minute
	// autoDebugName is the raw Siril output of the current pass, in the temp folder.
	autoDebugName = "eirin-siril-auto.txt"
)

// startAutoAnalysis starts the background analysis worker.
func (a *App) startAutoAnalysis() {
	ctx, stop := context.WithCancel(context.Background())
	wake := make(chan struct{}, 1)
	j := &a.autoAnalysis
	j.mu.Lock()
	j.wakeCh, j.stop = wake, stop
	j.mu.Unlock()
	go func() {
		delay := autoAnalysisDelay
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			case <-wake:
			}
			a.autoAnalysisPass(ctx)
			delay = autoAnalysisEvery
		}
	}()
}

// stopAutoAnalysis stops the worker (at shutdown).
func (a *App) stopAutoAnalysis() {
	j := &a.autoAnalysis
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.stop != nil {
		j.stop()
	}
}

// autoAnalysisBusy names what is using Siril or the library right now, or "".
func (a *App) autoAnalysisBusy() string {
	if a.stacks.isRunning() {
		return "a stack"
	}
	a.checks.mu.Lock()
	checking := a.checks.working
	a.checks.mu.Unlock()
	if checking {
		return "a project's frame check"
	}
	analysisMu.Lock()
	analyzing := analysisCancel != nil
	analysisMu.Unlock()
	if analyzing {
		return "the Library's analysis"
	}
	a.indexer.mu.Lock()
	indexing := a.indexer.cancel != nil
	a.indexer.mu.Unlock()
	if indexing {
		return "indexing"
	}
	return ""
}

// waitUntilFree waits while something else is busy; false if ctx ended.
func (a *App) waitUntilFree(ctx context.Context) bool {
	for {
		busy := a.autoAnalysisBusy()
		if busy == "" {
			return ctx.Err() == nil
		}
		a.emitAutoAnalysis(func(s *AutoAnalysisStatus) {
			s.Phase, s.WaitingFor, s.Current = AutoPhaseWaiting, busy, ""
		})
		select {
		case <-ctx.Done():
			return false
		case <-time.After(autoAnalysisPoll):
		}
	}
}

// autoAnalysisPass places unplaced frames from their headers (once), then
// analyzes every frame that needs it, newest first.
func (a *App) autoAnalysisPass(parent context.Context) {
	root := a.store().Load().RootFolder
	if root == "" {
		return
	}
	a.backfillLivetime(parent, root) // quick, and not analysis: done even when that is off
	if !a.autoAnalyzeEnabled() {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	j := &a.autoAnalysis
	j.mu.Lock()
	j.cancel = cancel
	if j.failed == nil {
		j.failed = map[string]bool{}
	}
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		j.cancel = nil
		j.mu.Unlock()
		cancel()
	}()

	if !a.waitUntilFree(ctx) || !a.backfillPointing(ctx, root) || !a.repairDecSigns(ctx, root) {
		a.finishAutoPass("")
		return
	}
	exe, err := a.stackingExecutable()
	if err != nil {
		a.finishAutoPass(err.Error())
		return
	}
	frames, err := a.store().GetFramesToAnalyze(root)
	if err != nil {
		a.finishAutoPass(err.Error())
		return
	}
	todo := frames[:0]
	j.mu.Lock()
	for _, f := range frames {
		if !indexer.IsRasterFile(f.NasPath) && !j.failed[f.NasPath] {
			todo = append(todo, f)
		}
	}
	j.mu.Unlock()
	if len(todo) == 0 {
		a.finishAutoPass("")
		return
	}

	debugPath := resetAnalysisDebugLog(autoDebugName, exe)
	sirilCtx := sirilpkg.WithLowPriority(ctx)
	done, errs, refreshed := 0, 0, 0
	lastRefresh := time.Now()
	a.emitAutoAnalysis(func(s *AutoAnalysisStatus) {
		s.Total, s.Done, s.Errors, s.Error = len(todo), 0, 0, ""
	})
	for _, f := range todo {
		if !a.waitUntilFree(ctx) {
			break
		}
		// A frame check or the Library may have got to it meanwhile.
		cur, err := a.store().GetFrames([]string{f.NasPath})
		if err != nil {
			break
		}
		frame, ok := cur[f.NasPath]
		if !ok || frame.Rejected || !needsAnalysis(frame) {
			done++
			continue
		}
		a.emitAutoAnalysis(func(s *AutoAnalysisStatus) {
			s.Phase, s.Current, s.WaitingFor, s.Done, s.Errors = AutoPhaseAnalyzing, frame.NasPath, "", done, errs
		})
		worked := a.analyzeFrame(sirilCtx, exe, frame.NasPath, frame, true, debugPath)
		if ctx.Err() != nil {
			break
		}
		done++
		if !worked {
			errs++
			j.mu.Lock()
			j.failed[frame.NasPath] = true
			j.mu.Unlock()
		}
		if time.Since(lastRefresh) >= autoAnalysisRefresh {
			a.emitEvent("library:updated", nil)
			lastRefresh, refreshed = time.Now(), done
		}
	}
	if done > refreshed {
		a.emitEvent("library:updated", nil)
	}
	a.emitAutoAnalysis(func(s *AutoAnalysisStatus) { s.Done, s.Errors = done, errs })
	a.finishAutoPass("")
}
