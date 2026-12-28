//go:build !server

package app

import (
	"context"
	"log/slog"
	"slices"
	"time"
)

// checkDebugName is the raw Siril output of the last frame check, in the
// temp folder (the Library's analysis has its own).
const checkDebugName = "eirin-siril-check.txt"

// checkStackPoll is how often a frame check waiting for a stack looks again.
const checkStackPoll = 2 * time.Second

// StartProjectCheck queues the project's frame check: its light frames that
// haven't been analyzed yet are analyzed with Siril, after any project
// already queued. Progress is emitted as "projectcheck:progress"; the
// result is read with GetProjectCheck.
func (a *App) StartProjectCheck(projectFolder string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	if _, err := a.projectByFolder(projectFolder); err != nil {
		return err
	}
	if _, err := a.stackingExecutable(); err != nil {
		return err
	}
	a.enqueueCheck(projectFolder)
	return nil
}

// CancelProjectCheck stops the project's frame check, or takes it out of
// the queue. Frames analyzed so far keep their metrics.
func (a *App) CancelProjectCheck(projectFolder string) {
	j := &a.checks
	j.mu.Lock()
	if j.current == projectFolder && j.cancel != nil {
		j.cancel()
		j.mu.Unlock()
		return
	}
	i := slices.Index(j.queue, projectFolder)
	if i < 0 {
		j.mu.Unlock()
		return
	}
	j.queue = slices.Delete(j.queue, i, i+1)
	p := ProjectCheckProgress{ProjectFolder: projectFolder, Phase: CheckPhaseCancelled}
	j.setLocked(p)
	j.mu.Unlock()
	a.emitEvent("projectcheck:progress", p)
}

// autoCheckProject starts the project's frame check after lights were added
// to it, if any of them need analyzing and Siril is there. Best effort: it
// never fails the caller.
func (a *App) autoCheckProject(projectFolder string) {
	a.checks.mu.Lock()
	auto := a.checks.auto
	a.checks.mu.Unlock()
	if !auto {
		return
	}
	go func() {
		lights, err := a.projectLights(projectFolder)
		if err != nil || !slices.ContainsFunc(lights, func(l checkLight) bool { return needsAnalysis(l.frame) }) {
			return
		}
		if _, err := a.stackingExecutable(); err != nil {
			slog.Info("frame check: not started", "project", projectFolder, "err", err)
			return
		}
		a.enqueueCheck(projectFolder)
	}()
}

// enqueueCheck adds the project to the queue (once) and starts the worker.
func (a *App) enqueueCheck(folder string) {
	j := &a.checks
	j.mu.Lock()
	if j.current == folder || slices.Contains(j.queue, folder) {
		j.mu.Unlock()
		return
	}
	j.queue = append(j.queue, folder)
	p := ProjectCheckProgress{ProjectFolder: folder, Phase: CheckPhaseQueued}
	j.setLocked(p)
	start := !j.working
	j.working = true
	j.mu.Unlock()
	a.emitEvent("projectcheck:progress", p)
	if start {
		go a.runChecks()
	}
}

// runChecks checks the queued projects one after another.
func (a *App) runChecks() {
	j := &a.checks
	for {
		j.mu.Lock()
		if len(j.queue) == 0 {
			j.working = false
			j.mu.Unlock()
			return
		}
		folder := j.queue[0]
		j.queue = j.queue[1:]
		ctx, cancel := context.WithCancel(context.Background())
		j.current, j.cancel = folder, cancel
		j.mu.Unlock()

		a.checkProject(ctx, folder)
		cancel()

		j.mu.Lock()
		j.current, j.cancel = "", nil
		j.mu.Unlock()
	}
}

func (a *App) emitCheck(p ProjectCheckProgress) {
	a.checks.mu.Lock()
	a.checks.setLocked(p)
	a.checks.mu.Unlock()
	a.emitEvent("projectcheck:progress", p)
}

// checkProject analyzes the project's lights that need it. Stacking uses
// every core, so while a stack runs it waits.
func (a *App) checkProject(ctx context.Context, folder string) {
	prog := ProjectCheckProgress{ProjectFolder: folder, Phase: CheckPhaseAnalyzing}
	lights, err := a.projectLights(folder)
	if err != nil {
		prog.Phase, prog.Error = CheckPhaseFailed, err.Error()
		a.emitCheck(prog)
		return
	}
	var pending []checkLight
	for _, l := range lights {
		if needsAnalysis(l.frame) {
			pending = append(pending, l)
		}
	}
	prog.Total = len(pending)
	if len(pending) == 0 {
		prog.Phase = CheckPhaseDone
		a.emitCheck(prog)
		return
	}
	exe := a.sirilCliExecutable()
	debugPath := resetAnalysisDebugLog(checkDebugName, exe)
	finish := func(phase string) {
		prog.Phase = phase
		a.emitCheck(prog)
		if prog.Done > 0 {
			a.emitEvent("library:updated", nil) // new metrics for the Library
		}
	}

	for _, l := range pending {
		for a.stacks.isRunning() {
			if prog.Phase != CheckPhaseWaiting {
				prog.Phase = CheckPhaseWaiting
				a.emitCheck(prog)
			}
			select {
			case <-ctx.Done():
			case <-time.After(checkStackPoll):
			}
			if ctx.Err() != nil {
				break
			}
		}
		if ctx.Err() != nil {
			finish(CheckPhaseCancelled)
			return
		}
		prog.Phase = CheckPhaseAnalyzing
		a.emitCheck(prog)
		ok := a.analyzeFrame(ctx, exe, l.frame.NasPath, l.frame, true, debugPath)
		if ctx.Err() != nil {
			finish(CheckPhaseCancelled)
			return
		}
		prog.Done++
		if !ok {
			prog.Errors++
		}
	}
	finish(CheckPhaseDone)
}
