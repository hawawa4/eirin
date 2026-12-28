//go:build !server

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/mcpserver"
	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// mcpProjectRef names a project.
type mcpProjectRef struct {
	ProjectID int64 `json:"projectId"`
}

// mcpProject finds a project by id: agents never give folders.
func (a *App) mcpProject(id int64) (Project, error) {
	projects, err := a.ListProjects()
	if err != nil {
		return Project{}, err
	}
	for _, p := range projects {
		if p.ID == id {
			return p, nil
		}
	}
	return Project{}, fmt.Errorf("no project with id %d: see list_projects", id)
}

type mcpProjectDetails struct {
	Project Project `json:"project"`
	// Frames counts the project's frames by type; Rejected those of them
	// rejected in the library.
	Frames   map[string]int      `json:"frames"`
	Rejected int                 `json:"rejectedFrames,omitempty"`
	Outputs  []ProjectOutputFile `json:"outputs"`
	// Stacks are the finished stacks a standard project merges in.
	Stacks []StackInput `json:"stacks,omitempty"`
	// LightStack is the latest stack of a standard project's lights.
	LightStack *mcpLightStack `json:"lightStack,omitempty"`
	Nights     []mcpNight     `json:"nights,omitempty"`
	// Mosaic is how far a standard project's lights spread on the sky.
	Mosaic  *stacking.MosaicSpread `json:"mosaic,omitempty"`
	Options StackingOptions        `json:"stackingOptions"`
	Check   mcpProjectCheck        `json:"frameCheck"`
}

// mcpLightStack says how many of a standard project's lights are in a stack.
type mcpLightStack struct {
	File        string `json:"file"`
	StackCount  int    `json:"stackCount"` // without stacks merged in
	Subs        int    `json:"subs"`       // there were when it was stacked
	SubsDeleted bool   `json:"subsDeleted"`
	Started     string `json:"started"`
}

// mcpNight is a night of a nightly project, with how far its subs spread on
// the sky (nil when too few have a position).
type mcpNight struct {
	NightSession
	Mosaic *stacking.MosaicSpread `json:"mosaic,omitempty"`
}

// mcpNights lists the nights of a nightly project.
func (a *App) mcpNights(folder string) ([]mcpNight, error) {
	sessions, err := a.GetNightSessions(folder)
	if err != nil {
		return nil, err
	}
	out := make([]mcpNight, len(sessions))
	for i, s := range sessions {
		out[i].NightSession = s
		entries, err := projectfs.ListSessionFrames(folder, s.Key)
		if err != nil || len(entries) == 0 {
			continue // stacked, and its subs are gone
		}
		byPath, err := a.store().GetFrames(entryPaths(entries))
		if err != nil {
			return nil, err
		}
		frames := make([]store.Frame, 0, len(byPath))
		for _, f := range byPath {
			frames = append(frames, f)
		}
		if spread, err := a.spreadOf(frames); err == nil {
			out[i].Mosaic = &spread
		}
	}
	return out, nil
}

func entryPaths(entries []projectfs.Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.SourcePath
	}
	return out
}

type mcpProjectCheck struct {
	Analyzed int          `json:"analyzed"`
	Pending  int          `json:"pending"`
	Kept     int          `json:"kept"`
	Suspects []mcpSuspect `json:"suspects"`
}

type mcpSuspect struct {
	Path    string   `json:"path"`
	Reasons []string `json:"reasons"`
}

func (a *App) mcpProjectDetails(id int64) (any, error) {
	p, err := a.mcpProject(id)
	if err != nil {
		return nil, err
	}
	d := mcpProjectDetails{Project: p, Frames: map[string]int{}, Check: mcpProjectCheck{Suspects: []mcpSuspect{}}}
	frames, err := a.GetProjectLibraryFrames(p.Folder)
	if err != nil {
		return nil, err
	}
	for _, f := range frames {
		d.Frames[f.FrameType]++
		if f.IsRejected {
			d.Rejected++
		}
	}
	if d.Outputs, err = a.GetProjectOutputFiles(p.Folder); err != nil {
		return nil, err
	}
	if d.Options, err = a.GetStackingOptions(p.Folder); err != nil {
		return nil, err
	}
	if p.Kind == store.ProjectKindNightly {
		if d.Nights, err = a.mcpNights(p.Folder); err != nil {
			return nil, err
		}
	} else {
		plan, err := a.GetStackPlan(p.Folder)
		if err != nil {
			return nil, err
		}
		d.Stacks, d.Mosaic = plan.Stacks, plan.Mosaic
		rows, err := a.store().ListSessionStacks(p.ID)
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			r := rows[len(rows)-1]
			d.LightStack = &mcpLightStack{File: filepath.Base(r.StackPath), StackCount: r.StackCount, Subs: r.Subs, SubsDeleted: r.SubsDeleted, Started: r.CreatedAt}
		}
	}
	check, err := a.GetProjectCheck(p.Folder)
	if err != nil {
		return nil, err
	}
	d.Check.Analyzed, d.Check.Pending, d.Check.Kept = check.Analyzed, check.Pending, check.Kept
	for _, s := range check.Suspects {
		m := mcpSuspect{Path: s.Frame.NasPath}
		for _, i := range s.Issues {
			m.Reasons = append(m.Reasons, i.Text)
		}
		d.Check.Suspects = append(d.Check.Suspects, m)
	}
	return d, nil
}

type mcpCreateProject struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind,omitempty" jsonschema:"standard (default): everything into one picture. nightly: one stack per night, object, telescope and filter, saved to the library"`
}

type mcpProjectFrames struct {
	ProjectID int64 `json:"projectId"`
	mcpSelection
}

type mcpProjectPaths struct {
	ProjectID int64    `json:"projectId"`
	Paths     []string `json:"paths"`
}

type mcpQueueCreate struct {
	Entries []StackQueueCreate `json:"entries" jsonschema:"key: the entry's key from list_stack_queue; name: the project's name, or empty for the suggested one"`
	Kind    string             `json:"kind,omitempty" jsonschema:"standard or nightly; the queue's own setting by default"`
}

type mcpQueueDone struct {
	Key  string `json:"key" jsonschema:"the entry's key"`
	Done bool   `json:"done" jsonschema:"true hides it for the number of days in the queue's settings, false brings it back"`
}

// mcpStackOptions are the options start_stack changes; the others stay as
// last used in the project. The JSON names are those of stacking.Options.
type mcpStackOptions struct {
	Engine               *string  `json:"engine,omitempty" jsonschema:"native (Eirin's GPU stacker) or siril"`
	FilterFrames         *bool    `json:"filterFrames,omitempty" jsonschema:"leave the worst frames out"`
	FilterRoundness      *float64 `json:"filterRoundness,omitempty" jsonschema:"percentage of frames to keep, by star roundness"`
	FilterWFWHM          *float64 `json:"filterWfwhm,omitempty" jsonschema:"percentage to keep, by weighted FWHM"`
	FilterBackground     *float64 `json:"filterBackground,omitempty" jsonschema:"percentage to keep, by background"`
	FilterStarCount      *float64 `json:"filterStarCount,omitempty" jsonschema:"percentage to keep, by star count"`
	Weighting            *string  `json:"weighting,omitempty" jsonschema:"noise, nbstars, wfwhm, or empty for none"`
	Framing              *string  `json:"framing,omitempty" jsonschema:"standard projects, native engine: empty (automatic), min (common area), mosaic (all of it, cropped to a clean rectangle) or full (all of it, uncropped: best before deleting the subs)"`
	BackgroundExtraction *bool    `json:"backgroundExtraction,omitempty" jsonschema:"standard projects"`
	BGESmoothing         *float64 `json:"bgeSmoothing,omitempty" jsonschema:"0 to 1, native engine"`
	SPCC                 *bool    `json:"spcc,omitempty" jsonschema:"standard projects: also save a colour-calibrated copy"`
	Destination          *string  `json:"destination,omitempty" jsonschema:"nightly projects: library folder for the stacks"`
	DeleteSubs           *bool    `json:"deleteSubs,omitempty" jsonschema:"nightly projects: delete each night's subs right after stacking, before anyone looked at the stack. Needs delete access; prefer delete_stacked_subs after looking at the stacks"`
}

type mcpStart struct {
	ProjectID int64           `json:"projectId"`
	Nights    []string        `json:"nights,omitempty" jsonschema:"nightly projects: keys of the nights to stack (get_project); all without a stack by default"`
	Options   mcpStackOptions `json:"options,omitempty"`
}

func (a *App) mcpStartStack(in mcpStart) (any, error) {
	p, err := a.mcpProject(in.ProjectID)
	if err != nil {
		return nil, err
	}
	opts, err := a.GetStackingOptions(p.Folder)
	if err != nil {
		return nil, err
	}
	opts.DeleteSubs = false // only when asked for now, not because it once was
	changes, err := json.Marshal(in.Options)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(changes, &opts); err != nil {
		return nil, err
	}
	if opts.DeleteSubs {
		if p.Kind != store.ProjectKindNightly {
			return nil, errors.New("deleteSubs is for nightly projects")
		}
		if !mcpserver.Load(a.mcpConfigPath()).Access.Allows(mcpserver.AccessDelete) {
			return nil, errors.New("deleteSubs needs delete access, which the user gives in Eirin's Settings, Agents")
		}
	}
	if p.Kind != store.ProjectKindNightly {
		if len(in.Nights) > 0 {
			return nil, errors.New("this isn't a nightly project: it has no nights")
		}
		if err := a.StartProjectStack(p.Folder, opts); err != nil {
			return nil, err
		}
		return map[string]any{"started": true, "options": opts.Normalize()}, nil
	}
	nights := in.Nights
	sessions, err := a.mcpNights(p.Folder)
	if err != nil {
		return nil, err
	}
	if len(nights) == 0 {
		for _, s := range sessions {
			if s.Stack == nil && s.Subs >= 2 {
				nights = append(nights, s.Key)
			}
		}
		if len(nights) == 0 {
			return nil, errors.New("every night already has a stack: name the nights to stack again")
		}
	}
	if err := a.StartNightStacks(p.Folder, nights, opts); err != nil {
		return nil, err
	}
	out := map[string]any{"started": true, "nights": nights, "options": opts.ForNight()}
	var mosaics []string
	for _, s := range sessions {
		if s.Mosaic != nil && s.Mosaic.Mosaic && slices.Contains(nights, s.Key) {
			mosaics = append(mosaics, s.Key)
		}
	}
	if opts.Native() && len(mosaics) > 0 {
		// Nights are aligned on one frame's stars, whatever the framing.
		out["warning"] = fmt.Sprintf("the subs of %s point at different places, and those too far from the reference frame are left out of the stack: compare its stackCount with the number of subs", strings.Join(mosaics, ", "))
	}
	return out, nil
}

type mcpStatus struct {
	Wait     int `json:"waitSeconds,omitempty" jsonschema:"answer only when the stack (or all of stack_projects) is over, or after this long: 50 at most"`
	LogLines int `json:"logLines,omitempty" jsonschema:"latest log lines to include: 0 by default, 300 at most"`
}

// mcpStackingStatus is the stacking status, with the run of stack_projects.
type mcpStackingStatus struct {
	StackingStatus
	Batch *mcpBatchStatus `json:"projects,omitempty"`
}

func (a *App) mcpStackStatus(ctx context.Context, in mcpStatus) (any, error) {
	until := time.Now().Add(time.Duration(min(in.Wait, 50)) * time.Second)
	for (a.stacks.isRunning() || a.mcp.batch.isRunning()) && time.Now().Before(until) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	s := a.GetStackingStatus()
	s.Log = s.Log[len(s.Log)-min(max(in.LogLines, 0), len(s.Log)):]
	return mcpStackingStatus{s, a.mcp.batch.snapshot()}, nil
}

type mcpSaveOutputs struct {
	ProjectID int64    `json:"projectId"`
	Files     []string `json:"files" jsonschema:"names of output files (get_project)"`
	Folder    string   `json:"folder" jsonschema:"folder of the library to copy them to: absolute, or relative to the library root"`
}

func (a *App) mcpSaveOutputs(in mcpSaveOutputs) (any, error) {
	p, err := a.mcpProject(in.ProjectID)
	if err != nil {
		return nil, err
	}
	root, err := a.mcpRoot()
	if err != nil {
		return nil, err
	}
	outputs, err := a.GetProjectOutputFiles(p.Folder)
	if err != nil {
		return nil, err
	}
	if len(in.Files) == 0 {
		return nil, errors.New("name the files")
	}
	var paths []string
	for _, name := range in.Files {
		i := slices.IndexFunc(outputs, func(o ProjectOutputFile) bool { return o.Name == name && o.FrameType != "" })
		if i < 0 {
			return nil, fmt.Errorf("%q is not a picture among the project's outputs", name)
		}
		paths = append(paths, outputs[i].Path)
	}
	dest := in.Folder
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(root, dest)
	}
	res, err := a.ImportOutputFiles(paths, dest)
	if err != nil {
		return nil, err
	}
	if len(res.Conflicts) > 0 {
		return nil, fmt.Errorf("nothing was copied, these are already there: %v", res.Conflicts)
	}
	return map[string]any{"copied": res.Copied, "folder": dest}, nil
}

type mcpDeleteProject struct {
	ProjectID    int64 `json:"projectId"`
	DeleteFolder bool  `json:"deleteFolder,omitempty" jsonschema:"also delete its folder, with any stacks and pictures not saved to the library. The library's frames stay"`
}

func (a *App) mcpDeleteProject(in mcpDeleteProject) (any, error) {
	p, err := a.mcpProject(in.ProjectID)
	if err != nil {
		return nil, err
	}
	if s := a.GetStackingStatus(); s.Phase == StackPhaseRunning && s.ProjectID == p.ID {
		return nil, errors.New("it is being stacked")
	}
	if err := a.DeleteProject(p.ID, in.DeleteFolder); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": p.Name, "folderDeleted": in.DeleteFolder}, nil
}

func (a *App) addProjectTools(r *mcpserver.Registry) {
	projects := []string{eventProjects, eventLibrary}
	write, del := mcpserver.AccessWrite, mcpserver.AccessDelete

	mcpTool(r, "list_stack_queue", "Stack queue",
		"Objects shot on several recent nights, ready to become projects, with the last project made from each; and the ones marked done.",
		func(context.Context, mcpNothing) (any, error) { return a.mcpQueue() })
	mcpTool(r, "list_projects", "List projects", "All projects.",
		func(context.Context, mcpNothing) (any, error) {
			list, err := a.ListProjects()
			return map[string]any{"projects": list}, err
		})
	mcpTool(r, "get_project", "Project details",
		"A project's frames, nights and their stacks, latest stack of its lights, output files, stacking options, and the frames that look bad.",
		func(_ context.Context, in mcpProjectRef) (any, error) { return a.mcpProjectDetails(in.ProjectID) })
	mcpTool(r, "get_stacking_status", "Stacking status",
		"The running or last stack: phase (idle, running, done, failed, cancelled), step, warnings and results.",
		func(ctx context.Context, in mcpStatus) (any, error) { return a.mcpStackStatus(ctx, in) })

	mcpChange(a, r, write, projects, "create_project", "Create a project", "Create an empty project; then add_frames_to_project.",
		func(_ context.Context, in mcpCreateProject) (any, error) {
			if in.Name == "" {
				return nil, errors.New("a project needs a name")
			}
			return a.CreateProject(in.Name, in.Description, in.Kind)
		})
	mcpChange(a, r, write, projects, "create_projects_from_queue", "Create projects from the stack queue",
		"Create a project per stack queue entry, with the entry's subs.",
		func(_ context.Context, in mcpQueueCreate) (any, error) {
			for i := range in.Entries {
				in.Entries[i].Key = queueKeyFromAgent(in.Entries[i].Key)
			}
			created, err := a.CreateStackQueueProjects(in.Entries, in.Kind)
			for i := range created {
				created[i].Key = queueKeyForAgent(created[i].Key)
			}
			return map[string]any{"projects": created}, err
		})
	mcpChange(a, r, write, projects, "set_queue_done", "Mark a queue entry done", "Mark a stack queue entry done, or bring it back.",
		func(_ context.Context, in mcpQueueDone) (any, error) { return a.mcpQueueDone(in) })
	mcpChange(a, r, write, projects, "add_frames_to_project", "Add frames to a project",
		"Link library frames into a project (the files stay where they are). Nightly projects take lights only and file them by night, object, telescope and filter.",
		func(_ context.Context, in mcpProjectFrames) (any, error) {
			p, err := a.mcpProject(in.ProjectID)
			if err != nil {
				return nil, err
			}
			frames, err := a.mcpSelect(in.mcpSelection)
			if err != nil {
				return nil, err
			}
			res, err := a.AddFramesToProjectDetailed(p.Folder, framePaths(frames), projectfs.ModeSymlink)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"added": res.Added, "alreadyPresent": res.AlreadyPresent, "skipped": len(res.Skipped),
				"skippedExamples": res.Skipped[:min(len(res.Skipped), 5)],
			}, nil
		})
	mcpChange(a, r, write, projects, "remove_frames_from_project", "Remove frames from a project",
		"Take frames out of a project. The library's files stay.",
		func(_ context.Context, in mcpProjectPaths) (any, error) {
			p, err := a.mcpProject(in.ProjectID)
			if err != nil {
				return nil, err
			}
			if len(in.Paths) == 0 {
				return nil, errors.New("name the frames")
			}
			return map[string]any{"project": p.Name}, a.RemoveFramesFromProject(p.Folder, in.Paths)
		})
	mcpChange(a, r, write, projects, "keep_project_frames", "Keep suspect frames",
		"Stop suggesting frames the project's frame check flagged.",
		func(_ context.Context, in mcpProjectPaths) (any, error) {
			p, err := a.mcpProject(in.ProjectID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"kept": len(in.Paths)}, a.KeepProjectFrames(p.Folder, in.Paths)
		})
	mcpChange(a, r, write, projects, "start_stack", "Stack a project",
		"Stack a project in the background, one at a time: a standard project into one picture in its folder, a nightly project into one stack per night in the library. Follow it with get_stacking_status.",
		func(_ context.Context, in mcpStart) (any, error) { return a.mcpStartStack(in) })
	mcpChange(a, r, write, nil, "cancel_stack", "Cancel the stack", "Stop the running stack, and stack_projects with it.",
		func(context.Context, mcpNothing) (any, error) {
			if !a.mcp.batch.stop() && !a.stacks.isRunning() {
				return nil, errors.New("nothing is being stacked")
			}
			a.CancelStacking()
			return map[string]any{"cancelling": true}, nil
		})
	mcpChange(a, r, write, projects, "save_project_outputs", "Save outputs to the library",
		"Copy a project's finished files to the library. Files named PROCESSED, FINAL or HERO become public.",
		func(_ context.Context, in mcpSaveOutputs) (any, error) { return a.mcpSaveOutputs(in) })

	mcpChange(a, r, del, projects, "delete_project", "Delete a project",
		"Delete a project from Eirin, and its folder if asked. The library's frames stay.",
		func(_ context.Context, in mcpDeleteProject) (any, error) { return a.mcpDeleteProject(in) })
}

// Queue keys are separated by a control character, which agents get wrong when
// they repeat it: they see and send a "|" instead.
func queueKeyForAgent(key string) string  { return strings.ReplaceAll(key, "\x1f", "|") }
func queueKeyFromAgent(key string) string { return strings.ReplaceAll(key, "|", "\x1f") }

// mcpQueue is the stack queue as agents see it.
func (a *App) mcpQueue() (any, error) {
	q, err := a.GetStackQueue()
	if err != nil {
		return nil, err
	}
	for i := range q.Entries {
		q.Entries[i].Key = queueKeyForAgent(q.Entries[i].Key)
		q.Entries[i].Keys = nil
	}
	for i := range q.Done {
		q.Done[i].Key = queueKeyForAgent(q.Done[i].Key)
		q.Done[i].Keys = nil
	}
	return q, nil
}

func (a *App) mcpQueueDone(in mcpQueueDone) (any, error) {
	in.Key = queueKeyFromAgent(in.Key)
	if in.Done {
		q, err := a.GetStackQueue()
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(q.Entries, func(e StackQueueEntry) bool { return e.Key == in.Key }) {
			return nil, errors.New("no such entry in the queue: see list_stack_queue")
		}
		return map[string]any{"done": true, "days": q.Settings.DoneDays}, a.MarkStackQueueDone(in.Key)
	}
	q, err := a.GetStackQueue()
	if err != nil {
		return nil, err
	}
	for _, d := range q.Done {
		if slices.Contains(d.Keys, in.Key) {
			return map[string]any{"done": false}, a.UndoStackQueueDone(d.Keys)
		}
	}
	return nil, errors.New("no such entry among the ones marked done")
}
