package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// StackingOptions are the stacking form's values (see stacking.Options).
type StackingOptions = stacking.Options

// defaultNightDestination is where per-night stacks go by default, inside
// the library root.
const defaultNightDestination = "individual_stacks"

// projectByFolder returns the project row for folder.
func (a *App) projectByFolder(folder string) (store.ProjectRow, error) {
	p, ok, err := a.store().GetProjectByFolder(folder)
	if err != nil {
		return store.ProjectRow{}, err
	}
	if !ok {
		return store.ProjectRow{}, fmt.Errorf("no project in %s", folder)
	}
	return p, nil
}

// GetStackingOptions returns the stacking form values last used in the
// project, or the defaults (Eirin's own stacker, or Siril when eirin-stack
// isn't there). A nightly project's destination defaults to
// <library root>/individual_stacks.
func (a *App) GetStackingOptions(projectFolder string) (StackingOptions, error) {
	p, err := a.projectByFolder(projectFolder)
	if err != nil {
		return StackingOptions{}, err
	}
	defaults := stacking.DefaultOptions()
	if !a.CheckNativeStacker().Available {
		defaults.Engine = stacking.EngineSiril
	}
	opts := defaults
	if p.StackOptions != "" {
		if err := json.Unmarshal([]byte(p.StackOptions), &opts); err != nil {
			opts = defaults
		}
	}
	opts = opts.Normalize()
	if p.Kind == store.ProjectKindNightly && opts.Destination == "" {
		if root := a.store().Load().RootFolder; root != "" {
			opts.Destination = filepath.Join(root, defaultNightDestination)
		}
	}
	return opts, nil
}

// StackInput is one existing stack in a standard project's stacks/ folder.
type StackInput struct {
	Name string `json:"name"`
	Path string `json:"path"` // the library file the project entry points at
	// StackCount is the stack's STACKCNT (subs in it): its weight in the
	// merge. 0 means the header doesn't say, and the stack counts as one sub.
	StackCount int     `json:"stackCount"`
	Livetime   float64 `json:"livetime"`
	Missing    bool    `json:"missing"` // the file it points at is gone
}

// StackPlan describes what stacking a standard project would do.
type StackPlan struct {
	Lights int          `json:"lights"`
	Stacks []StackInput `json:"stacks"`
	// Telescope is the Seestar model detected from the frames ("" if unknown);
	// Filter is their FILTER (IRCUT, LP).
	Telescope string `json:"telescope"`
	Filter    string `json:"filter"`
	// Mosaic is how far the lights' pointings spread, for the native engine's
	// framing (auto = mosaic when Mosaic.Mosaic); nil when too few lights
	// have a position.
	Mosaic *stacking.MosaicSpread `json:"mosaic"`
}

// GetStackPlan reports a standard project's stacking inputs: how many lights,
// and the stacks to merge with their weights.
func (a *App) GetStackPlan(projectFolder string) (StackPlan, error) {
	plan := StackPlan{Stacks: []StackInput{}}
	plan.Lights = stacking.CountFITS(filepath.Join(projectFolder, projectfs.DirLights))
	entries, err := projectfs.ListFrames(projectFolder)
	if err != nil {
		return plan, err
	}
	var paths []string
	for _, e := range entries {
		paths = append(paths, e.SourcePath)
		if e.Subdir != projectfs.DirStacks {
			continue
		}
		in := StackInput{Name: e.Name, Path: e.SourcePath}
		if info, err := stacking.ReadStackInfo(e.SourcePath); err == nil {
			in.StackCount = info.StackCount
			in.Livetime = info.Livetime
		} else if _, statErr := os.Stat(e.SourcePath); statErr != nil {
			in.Missing = true
		}
		plan.Stacks = append(plan.Stacks, in)
	}
	plan.Telescope, plan.Filter = a.detectScope(paths)
	if spread, err := a.mosaicSpread(projectFolder); err == nil {
		plan.Mosaic = &spread
	}
	return plan, nil
}

// detectScope returns the Seestar model and filter of the first frame among
// paths whose metadata names one.
func (a *App) detectScope(paths []string) (model, filter string) {
	frames, err := a.store().GetFrames(paths)
	if err != nil {
		return "", ""
	}
	for _, p := range paths {
		f, ok := frames[p]
		if !ok {
			continue
		}
		if m := stacking.DetectModel(f.Telescope, f.Instrument); m != "" {
			return m, f.Filter
		}
	}
	return "", ""
}

// NightStack is a finished per-night stack.
type NightStack struct {
	Path        string  `json:"path"`
	Name        string  `json:"name"`
	StackCount  int     `json:"stackCount"`
	Livetime    float64 `json:"livetime"`
	SubsDeleted bool    `json:"subsDeleted"`
	CreatedAt   string  `json:"createdAt"`
	Exists      bool    `json:"exists"` // the stack file is still in the library
}

// NightSession is one session (night × object × telescope × filter) of a
// nightly project.
type NightSession struct {
	Key       string  `json:"key"`
	Night     string  `json:"night"`
	Object    string  `json:"object"`
	Telescope string  `json:"telescope"`
	Filter    string  `json:"filter"`
	Subs      int     `json:"subs"`     // lights in the session folder
	Exposure  float64 `json:"exposure"` // their total exposure, seconds
	Missing   int     `json:"missing"`  // lights whose library file is gone
	// Stack is the session's latest stack, nil if it hasn't been stacked.
	Stack *NightStack `json:"stack"`
}

// GetNightSessions lists a nightly project's sessions, newest night first,
// with their subs and stack (if any).
func (a *App) GetNightSessions(projectFolder string) ([]NightSession, error) {
	p, err := a.projectByFolder(projectFolder)
	if err != nil {
		return nil, err
	}
	keys, err := projectfs.ListSessions(projectFolder)
	if err != nil {
		return nil, err
	}
	stacks, err := a.store().ListSessionStacks(p.ID)
	if err != nil {
		return nil, err
	}
	latest := map[string]store.SessionStackRow{}
	for _, s := range stacks {
		latest[s.SessionKey] = s // rows are oldest first
	}
	seen := map[string]bool{}
	var out []NightSession
	for _, k := range keys {
		seen[k] = true
		out = append(out, a.nightSession(projectFolder, k, latest))
	}
	for k := range latest {
		if !seen[k] {
			out = append(out, a.nightSession(projectFolder, k, latest))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Night != out[j].Night {
			return out[i].Night > out[j].Night
		}
		return out[i].Key < out[j].Key
	})
	if out == nil {
		out = []NightSession{}
	}
	return out, nil
}

// countMissing counts the paths with no file. It lists each folder once, far
// quicker on a NAS than asking about every file, and only asks about the
// names a listing doesn't have.
func countMissing(paths []string) int {
	listed := map[string]map[string]bool{}
	missing := 0
	for _, p := range paths {
		dir := filepath.Dir(p)
		names, ok := listed[dir]
		if !ok {
			names = map[string]bool{}
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if e.Type().IsRegular() {
					names[e.Name()] = true
				}
			}
			listed[dir] = names
		}
		if names[filepath.Base(p)] {
			continue
		}
		if _, err := os.Stat(p); err != nil {
			missing++
		}
	}
	return missing
}

func (a *App) nightSession(projectFolder, key string, latest map[string]store.SessionStackRow) NightSession {
	ns := NightSession{Key: key, Night: sessionNightFromKey(key)}
	entries, _ := projectfs.ListSessionFrames(projectFolder, key)
	paths := make([]string, len(entries))
	for i, e := range entries {
		paths[i] = e.SourcePath
	}
	frames, _ := a.store().GetFrames(paths)
	ns.Missing = countMissing(paths)
	metaSet := false
	for _, e := range entries {
		ns.Subs++
		f, ok := frames[e.SourcePath]
		if !ok {
			continue
		}
		ns.Exposure += f.ExpTime
		if !metaSet {
			s := stacking.SessionOf(f.DateObs, f.Object, f.Telescope, f.Filter, time.Local)
			ns.Night, ns.Object, ns.Telescope, ns.Filter = s.Night, s.Object, s.Telescope, s.Filter
			metaSet = true
		}
	}
	if r, ok := latest[key]; ok {
		_, statErr := os.Stat(r.StackPath)
		ns.Stack = &NightStack{
			Path:        r.StackPath,
			Name:        filepath.Base(r.StackPath),
			StackCount:  r.StackCount,
			Livetime:    r.Livetime,
			SubsDeleted: r.SubsDeleted,
			CreatedAt:   r.CreatedAt,
			Exists:      statErr == nil,
		}
		if !metaSet {
			if info, err := stacking.ReadStackInfo(r.StackPath); err == nil {
				ns.Object, ns.Filter = info.Object, strings.ToUpper(info.Filter)
				ns.Telescope = stacking.DetectModel(info.Telescope, info.Creator, info.Instrument)
			}
		}
	}
	return ns
}

// sessionNightFromKey reads the night back from a session key
// ("2026-06-05_M_100_S50_IRCUT" → "2026-06-05").
func sessionNightFromKey(key string) string {
	if i := strings.IndexByte(key, '_'); i > 0 {
		return key[:i]
	}
	return key
}
