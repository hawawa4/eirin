package app

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/hawawa4/eirin/internal/framecheck"
	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// A project's frame check: its light frames are analyzed with Siril (FWHM,
// stars, background) and compared with the frames of the same night, and
// the ones that look bad are suggested for removal, each with its reasons.
// It runs on its own when lights are added to a project (desktop), one
// project at a time, and waits while a stack is running.

// Frame check phases (ProjectCheckProgress.Phase).
const (
	CheckPhaseQueued    = "queued"
	CheckPhaseWaiting   = "waiting" // for the running stack to finish
	CheckPhaseAnalyzing = "analyzing"
	CheckPhaseDone      = "done"
	CheckPhaseCancelled = "cancelled"
	CheckPhaseFailed    = "failed"
)

// ProjectCheckProgress is the state of a project's frame check, emitted as
// "projectcheck:progress".
type ProjectCheckProgress struct {
	ProjectFolder string `json:"projectFolder"`
	Phase         string `json:"phase"`
	Total         int    `json:"total"`  // frames to analyze
	Done          int    `json:"done"`   // frames analyzed so far
	Errors        int    `json:"errors"` // frames Siril couldn't analyze
	Error         string `json:"error"`
}

// CheckIssue is one reason a frame looks bad.
type CheckIssue struct {
	// Metric is "unreadable", "fwhm", "stars" or "background".
	Metric  string  `json:"metric"`
	Text    string  `json:"text"`
	Value   float64 `json:"value"`
	Typical float64 `json:"typical"`
}

// FrameSuspect is a frame of a project that looks bad.
type FrameSuspect struct {
	Frame  LibraryFrame `json:"frame"`
	Issues []CheckIssue `json:"issues"`
}

// ProjectCheck is the result of a project's frame check.
type ProjectCheck struct {
	// Lights counts the project's light frames known to the library (rejected
	// ones aren't checked); Analyzed those with quality metrics, Failed those
	// Siril couldn't read, and Pending those not analyzed yet.
	Lights   int `json:"lights"`
	Analyzed int `json:"analyzed"`
	Failed   int `json:"failed"`
	Pending  int `json:"pending"`
	// Suspects are the frames that look bad, worst first, without the ones
	// the user chose to keep (counted in Kept).
	Suspects []FrameSuspect `json:"suspects"`
	Kept     int            `json:"kept"`
	// Progress is the check's analysis state (phase "" if none since startup).
	Progress ProjectCheckProgress `json:"progress"`
}

// checkLight is a light frame of a project, as the frame check sees it.
type checkLight struct {
	frame   store.Frame
	session string // the project's session folder, or the session it'd go to
}

// projectLights returns the project's non-rejected light frames known to the
// library, each once.
func (a *App) projectLights(projectFolder string) ([]checkLight, error) {
	entries, err := projectfs.ListFrames(projectFolder)
	if err != nil {
		return nil, fmt.Errorf("reading project folder: %w", err)
	}
	paths := make([]string, len(entries))
	for i, e := range entries {
		paths[i] = e.SourcePath
	}
	frames, err := a.store().GetFrames(paths)
	if err != nil {
		return nil, fmt.Errorf("reading library: %w", err)
	}
	seen := map[string]bool{}
	var out []checkLight
	for _, e := range entries {
		f, ok := frames[e.SourcePath]
		if !ok || f.FrameType != store.FrameTypeLight || f.Rejected || seen[f.NasPath] {
			continue
		}
		seen[f.NasPath] = true
		session := e.Session
		if session == "" {
			session = stacking.SessionOf(f.DateObs, f.Object, f.Telescope, f.Filter, time.Local).Key()
		}
		out = append(out, checkLight{frame: f, session: session})
	}
	return out, nil
}

// needsAnalysis reports whether the frame check should analyze f: it has
// no metrics yet and Siril hasn't given up on it.
func needsAnalysis(f store.Frame) bool {
	return !f.QualityAnalyzed && f.AnalysisError == ""
}

// GetProjectCheck returns the project's frame check: the frames that look
// bad so far (from the frames already analyzed) and the analysis state.
func (a *App) GetProjectCheck(projectFolder string) (ProjectCheck, error) {
	p, err := a.projectByFolder(projectFolder)
	if err != nil {
		return ProjectCheck{}, err
	}
	lights, err := a.projectLights(projectFolder)
	if err != nil {
		return ProjectCheck{}, err
	}
	kept, err := a.store().ProjectKeptFrames(p.ID)
	if err != nil {
		return ProjectCheck{}, err
	}
	res := ProjectCheck{Suspects: []FrameSuspect{}, Progress: a.checks.progressOf(projectFolder)}
	byPath := make(map[string]store.Frame, len(lights))
	in := make([]framecheck.Frame, 0, len(lights))
	for _, l := range lights {
		f := l.frame
		byPath[f.NasPath] = f
		res.Lights++
		switch {
		case f.QualityAnalyzed:
			res.Analyzed++
		case f.AnalysisError != "":
			res.Failed++
		default:
			res.Pending++
		}
		exp := strconv.FormatFloat(f.ExpTime, 'g', -1, 64)
		cf := framecheck.Frame{
			ID: f.NasPath,
			// A night (session) at one exposure; else the project's frames
			// from that scope and filter at that exposure.
			Group:    l.session + "|" + exp,
			Fallback: f.Telescope + "|" + f.Filter + "|" + exp,
			Analyzed: f.QualityAnalyzed,
			FWHMUnit: f.FWHMUnit,
		}
		if !f.QualityAnalyzed {
			cf.Failed = f.AnalysisError
		}
		if f.FWHM != nil {
			cf.FWHM = *f.FWHM
		}
		if f.StarCount != nil {
			cf.Stars = *f.StarCount
		}
		if f.Background != nil {
			cf.Background = *f.Background
		}
		in = append(in, cf)
	}
	for _, s := range framecheck.Check(in) {
		if kept[s.ID] {
			res.Kept++
			continue
		}
		fs := FrameSuspect{Frame: toLibraryFrame(byPath[s.ID]), Issues: make([]CheckIssue, len(s.Issues))}
		for i, is := range s.Issues {
			fs.Issues[i] = CheckIssue{Metric: is.Metric, Text: is.Text, Value: is.Value, Typical: is.Typical}
		}
		res.Suspects = append(res.Suspects, fs)
	}
	return res, nil
}

// KeepProjectFrames keeps frames the frame check flagged: they are no
// longer suggested in this project.
func (a *App) KeepProjectFrames(projectFolder string, nasPaths []string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	p, err := a.projectByFolder(projectFolder)
	if err != nil {
		return err
	}
	return a.store().KeepProjectFrames(p.ID, nasPaths)
}

// UnkeepProjectFrames undoes KeepProjectFrames.
func (a *App) UnkeepProjectFrames(projectFolder string, nasPaths []string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	p, err := a.projectByFolder(projectFolder)
	if err != nil {
		return err
	}
	return a.store().UnkeepProjectFrames(p.ID, nasPaths)
}

// checkJob is the frame check queue: one project is analyzed at a time,
// the others wait their turn.
type checkJob struct {
	mu       sync.Mutex
	auto     bool     // start a check when lights are added (set at desktop startup)
	working  bool     // the worker goroutine is running
	queue    []string // project folders waiting
	current  string   // project folder being checked ("" = none)
	cancel   context.CancelFunc
	progress map[string]ProjectCheckProgress
}

// progressOf returns the latest state of the project's check (phase "" if
// it hasn't run).
func (j *checkJob) progressOf(folder string) ProjectCheckProgress {
	j.mu.Lock()
	defer j.mu.Unlock()
	if p, ok := j.progress[folder]; ok {
		return p
	}
	return ProjectCheckProgress{ProjectFolder: folder}
}

// setLocked stores the project's state; j.mu must be held.
func (j *checkJob) setLocked(p ProjectCheckProgress) {
	if j.progress == nil {
		j.progress = map[string]ProjectCheckProgress{}
	}
	j.progress[p.ProjectFolder] = p
}
