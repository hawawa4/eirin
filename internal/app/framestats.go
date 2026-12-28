package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/nativestack"
	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// The stacking form's frame-filter graphs: how a project's lights are spread
// in FWHM, roundness, background and star count. eirin-stack measures them
// (the numbers its own filters use), once per sub: the results are kept in
// the database.

// FrameStat is one light as the stacker measures it.
type FrameStat struct {
	// Set is the frames filtered together: the session of a nightly project,
	// "" in a standard one.
	Set        string  `json:"set"`
	FWHM       float64 `json:"fwhm"`
	Roundness  float64 `json:"roundness"`
	Background float64 `json:"background"` // 0–1
	Stars      int     `json:"stars"`
	// RegStars weighs the FWHM into the filter's wFWHM (see
	// nativestack.Measurement).
	RegStars int `json:"regStars"`
}

// FrameStats is what is known of the lights a stack would use.
type FrameStats struct {
	Total    int         `json:"total"`    // lights to stack
	Measured []FrameStat `json:"measured"` // those already measured
}

// FrameStatsProgress is emitted as "framestats:progress" while MeasureFrames
// runs, with the lights measured since the last one.
type FrameStatsProgress struct {
	ProjectFolder string      `json:"projectFolder"`
	Frames        []FrameStat `json:"frames"`
}

// frameStatsEvery is how often MeasureFrames saves and reports its results.
const frameStatsEvery = 400 * time.Millisecond

// statLight is a light of a stack: its library file and its set.
type statLight struct{ path, set string }

// stackLights lists the lights a stack of the project would use: its lights,
// or those of the given sessions of a nightly project.
func stackLights(projectFolder string, sessionKeys []string) ([]statLight, error) {
	entries, err := projectfs.ListFrames(projectFolder)
	if err != nil {
		return nil, fmt.Errorf("reading project folder: %w", err)
	}
	sets := map[string]bool{}
	for _, k := range sessionKeys {
		sets[k] = true
	}
	if len(sets) == 0 {
		sets[""] = true
	}
	var out []statLight
	for _, e := range entries {
		if e.Subdir != projectfs.DirLights || !sets[e.Session] || strings.HasPrefix(e.Name, ".") || !stacking.IsFITSName(e.Name) {
			continue
		}
		out = append(out, statLight{path: e.SourcePath, set: e.Session})
	}
	return out, nil
}

func toFrameStat(m store.SubMetrics, set string) FrameStat {
	return FrameStat{Set: set, FWHM: m.FWHM, Roundness: m.Roundness, Background: m.Background, Stars: m.Stars, RegStars: m.RegStars}
}

// frameStats returns the known measurements of lights, and the lights
// without one.
func (a *App) frameStats(lights []statLight) (FrameStats, []statLight, error) {
	paths := make([]string, len(lights))
	for i, l := range lights {
		paths[i] = l.path
	}
	known, err := a.store().GetSubMetrics(paths)
	if err != nil {
		return FrameStats{}, nil, err
	}
	st := FrameStats{Total: len(lights), Measured: []FrameStat{}}
	var missing []statLight
	for _, l := range lights {
		if m, ok := known[l.path]; ok {
			st.Measured = append(st.Measured, toFrameStat(m, l.set))
		} else {
			missing = append(missing, l)
		}
	}
	return st, missing, nil
}

// GetFrameStats returns the measurements already known of the lights a stack
// would use (sessionKeys: the nights chosen in a nightly project).
func (a *App) GetFrameStats(projectFolder string, sessionKeys []string) (FrameStats, error) {
	if _, err := a.projectByFolder(projectFolder); err != nil {
		return FrameStats{}, err
	}
	lights, err := stackLights(projectFolder, sessionKeys)
	if err != nil {
		return FrameStats{}, err
	}
	st, _, err := a.frameStats(lights)
	return st, err
}

// MeasureFrames measures the lights GetFrameStats has no numbers for,
// reporting them as "framestats:progress", and returns all of them.
// Cancelling the call stops it; what was measured so far is kept. A sub that
// can't be read is left out (Total still counts it).
func (a *App) MeasureFrames(ctx context.Context, projectFolder string, sessionKeys []string) (FrameStats, error) {
	if err := a.requireWritable(); err != nil {
		return FrameStats{}, err
	}
	if _, err := a.projectByFolder(projectFolder); err != nil {
		return FrameStats{}, err
	}
	lights, err := stackLights(projectFolder, sessionKeys)
	if err != nil {
		return FrameStats{}, err
	}
	st, missing, err := a.frameStats(lights)
	if err != nil || len(missing) == 0 {
		return st, err
	}
	if a.stacks.isRunning() {
		return st, errors.New("a stack is running")
	}
	exe := a.nativeStackerExecutable()
	if !nativestack.Check(exe).Available {
		return st, fmt.Errorf("eirin-stack not found (%s)", exe)
	}

	sets := make(map[string]string, len(missing))
	paths := make([]string, 0, len(missing))
	for _, l := range missing {
		if _, dup := sets[l.path]; !dup {
			paths = append(paths, l.path)
		}
		sets[l.path] = l.set
	}
	var batch []store.SubMetrics
	last := time.Now()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := a.store().SaveSubMetrics(batch); err != nil {
			slog.Warn("frame stats: save", "err", err)
		}
		p := FrameStatsProgress{ProjectFolder: projectFolder, Frames: make([]FrameStat, len(batch))}
		for i, m := range batch {
			p.Frames[i] = toFrameStat(m, sets[m.NasPath])
		}
		st.Measured = append(st.Measured, p.Frames...)
		a.emitEvent("framestats:progress", p)
		batch, last = nil, time.Now()
	}
	err = nativestack.Measure(ctx, exe, paths, func(m nativestack.Measurement) {
		if m.Error != "" {
			slog.Warn("frame stats", "err", m.Error)
			return
		}
		batch = append(batch, store.SubMetrics{NasPath: m.File, FWHM: m.FWHM, Roundness: m.Roundness, Background: m.Background, Stars: m.Stars, RegStars: m.RegStars})
		if time.Since(last) >= frameStatsEvery {
			flush()
		}
	})
	flush()
	return st, err
}
