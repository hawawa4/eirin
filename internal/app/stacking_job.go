package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/hawawa4/eirin/internal/store"
)

// Stacking job phases.
const (
	StackPhaseIdle      = "idle"
	StackPhaseRunning   = "running"
	StackPhaseDone      = "done"
	StackPhaseFailed    = "failed"
	StackPhaseCancelled = "cancelled"
)

// StackingResult is the outcome of one stack: a project stack, or one
// session of a nightly project.
type StackingResult struct {
	Session    string   `json:"session"` // session key; "" for a project stack
	OK         bool     `json:"ok"`
	Error      string   `json:"error"`
	Outputs    []string `json:"outputs"`    // files saved (project folder, or library for nights)
	StackCount int      `json:"stackCount"` // subs in the stack (STACKCNT)
	// Subs is how many subs the session had; SubsDeleted how many of them
	// were deleted from the library afterwards.
	Subs        int `json:"subs"`
	SubsDeleted int `json:"subsDeleted"`
}

// StackingStatus is the state of the stacking job, emitted as
// "stacking:progress".
type StackingStatus struct {
	Phase         string `json:"phase"`
	ProjectFolder string `json:"projectFolder"`
	// ProjectID and ProjectName identify the project being stacked, so any
	// view can name it and link to it.
	ProjectID   int64  `json:"projectId"`
	ProjectName string `json:"projectName"`
	// Kind is "project" (a standard project's stack) or "nights".
	Kind         string           `json:"kind"`
	Session      string           `json:"session"` // session being stacked
	SessionIndex int              `json:"sessionIndex"`
	SessionCount int              `json:"sessionCount"`
	Step         string           `json:"step"`
	Log          []string         `json:"log"` // the latest Siril log lines
	Warnings     []string         `json:"warnings"`
	Error        string           `json:"error"`
	Results      []StackingResult `json:"results"`
	LogFile      string           `json:"logFile"`
	StartedAt    string           `json:"startedAt"`
	FinishedAt   string           `json:"finishedAt"`
}

// stackLogLines is how many Siril log lines the status keeps.
const stackLogLines = 300

// stackEmitInterval throttles progress events caused by log lines alone.
const stackEmitInterval = 300 * time.Millisecond

var errStackingRunning = errors.New("a stack is already running — wait for it to finish or cancel it")

// stackJob tracks the single stacking job (Siril uses every core; one at a time).
type stackJob struct {
	mu       sync.Mutex
	running  bool
	cancel   context.CancelFunc
	status   StackingStatus
	lastEmit time.Time
}

func (j *stackJob) begin(p store.ProjectRow, kind string) (context.Context, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.running {
		return nil, errStackingRunning
	}
	ctx, cancel := context.WithCancel(context.Background())
	j.running = true
	j.cancel = cancel
	j.status = StackingStatus{
		Phase:         StackPhaseRunning,
		ProjectFolder: p.Folder,
		ProjectID:     p.ID,
		ProjectName:   p.Name,
		Kind:          kind,
		Log:           []string{},
		Warnings:      []string{},
		Results:       []StackingResult{},
		StartedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	return ctx, nil
}

// isRunning reports whether a stack is running.
func (j *stackJob) isRunning() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.running
}

// snapshot returns a copy of the status that shares no slices with the job.
func (j *stackJob) snapshot() StackingStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.copyLocked()
}

func (j *stackJob) copyLocked() StackingStatus {
	s := j.status
	s.Log = append([]string{}, j.status.Log...)
	s.Warnings = append([]string{}, j.status.Warnings...)
	s.Results = append([]StackingResult{}, j.status.Results...)
	if s.Phase == "" {
		s.Phase = StackPhaseIdle
	}
	return s
}

// update changes the status; it returns a snapshot to emit, or ok=false when
// a log-only change comes too soon after the last event.
func (j *stackJob) update(force bool, f func(s *StackingStatus)) (StackingStatus, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f(&j.status)
	if len(j.status.Log) > stackLogLines {
		j.status.Log = append([]string{}, j.status.Log[len(j.status.Log)-stackLogLines:]...)
	}
	if !force && time.Since(j.lastEmit) < stackEmitInterval {
		return StackingStatus{}, false
	}
	j.lastEmit = time.Now()
	return j.copyLocked(), true
}

func (j *stackJob) finish(phase, errMsg string) StackingStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status.Phase = phase
	j.status.Error = errMsg
	j.status.Step = ""
	j.status.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	j.running = false
	if j.cancel != nil {
		j.cancel()
		j.cancel = nil
	}
	return j.copyLocked()
}

func (j *stackJob) stop() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancel != nil {
		j.cancel()
	}
}

// GetStackingStatus returns the stacking job's latest state (phase "idle" if
// nothing has run since startup).
func (a *App) GetStackingStatus() StackingStatus {
	return a.stacks.snapshot()
}

// CancelStacking stops the running stack: Siril is killed and the current
// step abandoned. Nothing in the library is touched by a cancelled step.
func (a *App) CancelStacking() {
	a.stacks.stop()
}

func (a *App) emitStacking(force bool, f func(s *StackingStatus)) {
	if s, ok := a.stacks.update(force, f); ok {
		a.emitEvent("stacking:progress", s)
	}
}
