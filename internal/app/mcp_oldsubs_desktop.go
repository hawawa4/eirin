//go:build !server

package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hawawa4/eirin/internal/fits"
	"github.com/hawawa4/eirin/internal/mcpserver"
	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
	"golang.org/x/sync/errgroup"
)

// Clearing old subs: find them per target, make one project of each target,
// stack them all, check the stacks, and only then delete the subs. Each step
// is a tool that can be repeated: what was done already shows in the next
// answers, so another agent can carry on. The procedure is clearOldSubsGuide.

// ---- Finding them ----

type mcpOldSubs struct {
	To        string `json:"to" jsonschema:"last night that counts as old, YYYY-MM-DD (a night runs noon to noon)"`
	Object    string `json:"object,omitempty" jsonschema:"only this object"`
	Telescope string `json:"telescope,omitempty" jsonschema:"part of the telescope's name"`
	Folder    string `json:"folder,omitempty" jsonschema:"only this folder of the library, at any depth"`
	MinSubs   *int   `json:"minSubs,omitempty" jsonschema:"leave out targets with fewer subs: 20 by default"`
	Limit     int    `json:"limit,omitempty" jsonschema:"targets per page: 50 by default, 200 at most"`
	Offset    int    `json:"offset,omitempty"`
}

// mcpOldTarget is a target with old subs, and what was already done about it.
type mcpOldTarget struct {
	mcpserver.OldSubs
	Mosaic *stacking.MosaicSpread `json:"mosaic,omitempty"`
	// Projects link some of the subs.
	Projects []mcpOldProject `json:"projects,omitempty"`
}

type mcpOldProject struct {
	ID      int64  `json:"projectId"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Subs    int    `json:"subs"` // of these
	Stacked bool   `json:"stacked"`
}

func (a *App) oldSubs(in mcpOldSubs) ([]mcpserver.OldSubs, error) {
	if _, err := time.Parse(time.DateOnly, in.To); err != nil {
		return nil, errors.New("to must be a night, YYYY-MM-DD")
	}
	if in.To >= stacking.NightOf(time.Now().UTC().Format("2006-01-02T15:04:05"), time.Local) {
		return nil, errors.New("to must be before tonight")
	}
	all, root, err := a.mcpFilter(mcpserver.FrameFilter{
		Object: in.Object, Rejected: mcpserver.RejectedInclude,
	})
	if err != nil {
		return nil, err
	}
	var out []mcpserver.OldSubs
	folder := in.Folder
	if folder != "" && !filepath.IsAbs(folder) {
		folder = filepath.Join(root, folder)
	}
	for _, g := range mcpserver.GroupOldSubs(all, in.To, root, time.Local) {
		dir := filepath.Join(root, g.Folder)
		if (in.Telescope != "" && !strings.Contains(strings.ToLower(g.Telescope), strings.ToLower(in.Telescope))) ||
			(folder != "" && dir != filepath.Clean(folder) && !insideFolder(folder, dir)) {
			continue
		}
		out = append(out, g)
	}
	return out, nil
}

func (a *App) mcpFindOldSubs(in mcpOldSubs) (any, error) {
	groups, err := a.oldSubs(in)
	if err != nil {
		return nil, err
	}
	least := 20
	if in.MinSubs != nil {
		least = max(2, *in.MinSubs)
	}
	uses, err := a.projectsByFrame()
	if err != nil {
		return nil, err
	}
	var total, small struct {
		Targets int     `json:"targets"`
		Frames  int     `json:"frames"`
		SizeGB  float64 `json:"sizeGB"`
	}
	chosen := groups[:0]
	for _, g := range groups {
		t := &total
		if g.Frames < least {
			t = &small
		} else {
			chosen = append(chosen, g)
		}
		t.Targets++
		t.Frames += g.Frames
		t.SizeGB = math.Round((t.SizeGB+g.SizeGB)*100) / 100
	}
	if in.Limit <= 0 {
		in.Limit = 50
	}
	from := min(max(in.Offset, 0), len(chosen))
	to := min(from+min(in.Limit, 200), len(chosen))
	stacked := map[int64]bool{}
	out := []mcpOldTarget{}
	for _, g := range chosen[from:to] {
		t := mcpOldTarget{OldSubs: g}
		if spread, err := a.spreadOf(g.Subs); err == nil {
			t.Mosaic = &spread
		}
		byID := map[int64]int{} // project → place in t.Projects
		for _, f := range g.Subs {
			for _, p := range uses[f.NasPath] {
				i, ok := byID[p.ID]
				if !ok {
					if _, known := stacked[p.ID]; !known {
						rows, err := a.store().ListSessionStacks(p.ID)
						if err != nil {
							return nil, err
						}
						stacked[p.ID] = len(rows) > 0
					}
					i = len(t.Projects)
					byID[p.ID] = i
					t.Projects = append(t.Projects, mcpOldProject{ID: p.ID, Name: p.Name, Kind: p.Kind, Stacked: stacked[p.ID]})
				}
				t.Projects[i].Subs++
			}
		}
		out = append(out, t)
	}
	return map[string]any{"total": total, "tooFewSubs": small, "targets": out, "hasMore": to < len(chosen)}, nil
}

// ---- Projects ----

type mcpOldSubsProjects struct {
	To      string            `json:"to" jsonschema:"the same night as in find_old_subs"`
	Targets []mcpOldSubsTaken `json:"targets"`
}

type mcpOldSubsTaken struct {
	Key   string    `json:"key"`
	Count int       `json:"expectedCount" jsonschema:"the target's frames, as find_old_subs gave them (or the panel's, from search_frames); nothing is done for it if they differ"`
	Panel *mcpPanel `json:"panel,omitempty" jsonschema:"only one panel of a large mosaic: its subs near a position"`
}

type mcpPanel struct {
	Name   string  `json:"name" jsonschema:"for the project's name"`
	RA     float64 `json:"raDeg"`
	Dec    float64 `json:"decDeg"`
	Radius float64 `json:"radiusDeg"`
	Night  string  `json:"night,omitempty" jsonschema:"only this night, YYYY-MM-DD"`
}

type mcpOldSubsProject struct {
	Key       string `json:"key"`
	Panel     string `json:"panel,omitempty"`
	ProjectID int64  `json:"projectId,omitempty"`
	Name      string `json:"name,omitempty"`
	// Mount is EQ or alt-az when the target was shot in both.
	Mount string `json:"mount,omitempty"`
	Subs  int    `json:"subs,omitempty"`
	Error string `json:"error,omitempty"`
}

func (a *App) mcpCreateOldSubsProjects(in mcpOldSubsProjects) (any, error) {
	if len(in.Targets) == 0 {
		return nil, errors.New("name the targets")
	}
	groups, err := a.oldSubs(mcpOldSubs{To: in.To})
	if err != nil {
		return nil, err
	}
	uses, err := a.projectsByFrame()
	if err != nil {
		return nil, err
	}
	out := []mcpOldSubsProject{}
	for _, t := range in.Targets {
		res := mcpOldSubsProject{Key: t.Key}
		if t.Panel != nil {
			res.Panel = t.Panel.Name
		}
		made, err := a.takeOldSubs(groups, t, in.To, uses)
		if err != nil {
			res.Error = err.Error()
			out = append(out, res)
		}
		for _, m := range made {
			res.ProjectID, res.Name, res.Mount, res.Subs = m.project.ID, m.project.Name, m.mount, m.subs
			out = append(out, res)
		}
	}
	return map[string]any{"projects": out}, nil
}

// madeProject is a project made of a target's subs, or of those shot with the
// mount in one mode.
type madeProject struct {
	project Project
	mount   string
	subs    int
}

// takeOldSubs makes the projects of a target of groups, or of one of its
// panels, and adds its subs to uses: one project, or one per mount mode. It
// makes all of them or none.
func (a *App) takeOldSubs(groups []mcpserver.OldSubs, t mcpOldSubsTaken, to string, uses map[string][]Project) ([]madeProject, error) {
	i := slices.IndexFunc(groups, func(g mcpserver.OldSubs) bool { return g.Key == t.Key })
	if i < 0 {
		return nil, errors.New("no such target: see find_old_subs")
	}
	g, panel := groups[i], ""
	if t.Panel != nil {
		if panel = strings.TrimSpace(t.Panel.Name); panel == "" {
			return nil, errors.New("the panel needs a name")
		}
		var err error
		near := mcpserver.FrameFilter{RA: &t.Panel.RA, Dec: &t.Panel.Dec, Radius: t.Panel.Radius, From: t.Panel.Night, To: t.Panel.Night}
		if g.Subs, err = near.Apply(g.Subs, "", time.Local); err != nil {
			return nil, err
		}
	}
	if len(g.Subs) != t.Count {
		return nil, fmt.Errorf("it has %d subs, not %d", len(g.Subs), t.Count)
	}
	for _, f := range g.Subs {
		if ps := uses[f.NasPath]; len(ps) > 0 {
			return nil, fmt.Errorf("the project %q (%d) uses some of its subs already", ps[0].Name, ps[0].ID)
		}
	}
	modes, err := byMountMode(g.Subs)
	if err != nil {
		return nil, err
	}
	var made []madeProject
	for _, m := range modes {
		p, err := a.oldSubsProject(g, strings.TrimSpace(panel+" "+m.name), to, m.subs)
		if err != nil {
			for _, m := range made { // links only
				err = errors.Join(err, a.DeleteProject(m.project.ID, true))
			}
			return nil, err
		}
		made = append(made, madeProject{p, m.name, len(m.subs)})
	}
	for i, m := range modes {
		for _, f := range m.subs {
			uses[f.NasPath] = append(uses[f.NasPath], made[i].project)
		}
	}
	return made, nil
}

// mountSubs are the subs shot with the mount in one mode.
type mountSubs struct {
	name string // "" when all subs are of one mode
	subs []store.Frame
}

// byMountMode splits subs by the mount's mode, which Seestars write in the
// header: in EQ mode the frame is turned, and in alt-az mode the sky turns in
// it, so one stack of both has empty corners or little area. Subs that don't
// say are a group of their own.
func byMountMode(subs []store.Frame) ([]mountSubs, error) {
	modes := make([]string, len(subs))
	var g errgroup.Group
	g.SetLimit(16) // small reads, slow one by one from a NAS
	for i, f := range subs {
		g.Go(func() error {
			h, err := fits.ReadFITSHeader(f.NasPath)
			if err != nil {
				return fmt.Errorf("%s can't be read: %w", filepath.Base(f.NasPath), err)
			}
			switch mode, ok := h.Extra["EQMODE"]; {
			case !ok:
				modes[i] = "unknown mount mode"
			case fmt.Sprint(mode) == "0":
				modes[i] = "alt-az"
			default:
				modes[i] = "EQ"
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	var out []mountSubs
	for i, f := range subs {
		j := slices.IndexFunc(out, func(m mountSubs) bool { return m.name == modes[i] })
		if j < 0 {
			j = len(out)
			out = append(out, mountSubs{name: modes[i]})
		}
		out[j].subs = append(out[j].subs, f)
	}
	if len(out) == 1 {
		out[0].name = ""
	}
	return out, nil
}

// oldSubsProject makes a project of subs of a target, all of them or no
// project, with the options for a stack that can replace them. part says which
// subs they are, when they aren't all of the target's.
func (a *App) oldSubsProject(g mcpserver.OldSubs, part, to string, subs []store.Frame) (Project, error) {
	base := strings.Join(strings.Fields(strings.Join([]string{"Old subs", strings.TrimSuffix(filepath.Base(g.Folder), "_sub"), scopeModel(g.Telescope), g.Filter, part}, " ")), " ")
	name, folder := base, a.store().Load().ProjectsFolder
	for n := 2; ; n++ {
		if _, err := os.Lstat(filepath.Join(folder, sanitizeFolderName(name))); errors.Is(err, os.ErrNotExist) {
			break
		} else if n > 99 {
			return Project{}, fmt.Errorf("there are too many projects called %q", base)
		}
		name = fmt.Sprintf("%s %d", base, n)
	}
	p, err := a.CreateProject(name, "Subs up to "+to+", to be replaced by their stack", store.ProjectKindStandard)
	if err != nil {
		return Project{}, err
	}
	res, err := a.AddFramesToProjectDetailed(p.Folder, framePaths(subs), projectfs.ModeSymlink)
	if err == nil && res.Added != len(subs) {
		err = fmt.Errorf("only %d of its %d subs could be linked", res.Added, len(subs))
	}
	if err != nil {
		if e := a.DeleteProject(p.ID, true); e != nil { // links only
			err = errors.Join(err, e)
		}
		return Project{}, err
	}
	spread, err := a.spreadOf(subs)
	a.rememberStackOptions(p.ID, oldSubsOptions(err == nil && spread.Mosaic))
	return p, nil
}

// scopeModel is a telescope's name without its serial number.
func scopeModel(telescope string) string {
	model, _, _ := strings.Cut(telescope, "_")
	return strings.TrimSpace(model)
}

// oldSubsOptions are the options for a stack that replaces its subs: a frame
// full of data (of a mosaic everything, as its common area is small), and
// nothing applied to it, because that can still be done later.
func oldSubsOptions(mosaic bool) StackingOptions {
	o := stacking.DefaultOptions()
	o.Engine, o.Framing = stacking.EngineNative, stacking.FramingMin
	if mosaic {
		o.Framing = stacking.FramingFull
	}
	o.BackgroundExtraction, o.SPCC = false, false
	return o.Normalize()
}

// ---- Stacking them all ----

// mcpBatch stacks several projects, one after another.
type mcpBatch struct {
	mu     sync.Mutex
	cancel context.CancelFunc // while running
	status *mcpBatchStatus
}

type mcpBatchStatus struct {
	Running bool           `json:"running"`
	SaveTo  string         `json:"saveTo,omitempty"` // "": each target's own folder
	Items   []mcpBatchItem `json:"projects"`
}

type mcpBatchItem struct {
	ProjectID int64  `json:"projectId"`
	Name      string `json:"name"`
	// State is waiting, stacking, saved (its stack is in the library), failed
	// or cancelled.
	State string `json:"state"`
	Stack string `json:"stack,omitempty"` // in the library
	Error string `json:"error,omitempty"`
}

func (b *mcpBatch) isRunning() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cancel != nil
}

func (b *mcpBatch) stop() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancel == nil {
		return false
	}
	b.cancel()
	return true
}

func (b *mcpBatch) snapshot() *mcpBatchStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.status == nil {
		return nil
	}
	s := *b.status
	s.Items = slices.Clone(s.Items)
	return &s
}

func (b *mcpBatch) set(i int, state, stack string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	it := &b.status.Items[i]
	it.State, it.Stack = state, stack
	if err != nil {
		it.Error = err.Error()
	}
}

type mcpStackProjects struct {
	ProjectIDs []int64 `json:"projectIds" jsonschema:"standard projects; those whose stack is in the library already are skipped"`
	SaveTo     string  `json:"saveTo,omitempty" jsonschema:"library folder for all the stacks: absolute, or relative to the library root. By default each goes to its target's own folder, such as M 48 S50"`
}

func (a *App) mcpStackProjects(in mcpStackProjects) (any, error) {
	if len(in.ProjectIDs) == 0 {
		return nil, errors.New("name the projects")
	}
	root, err := a.mcpRoot()
	if err != nil {
		return nil, err
	}
	dest := in.SaveTo
	if dest != "" {
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(root, dest)
		}
		if err := a.validateOutputDest(dest); err != nil {
			return nil, err
		}
	}
	var projects []Project
	status := &mcpBatchStatus{Running: true, SaveTo: dest}
	for _, id := range in.ProjectIDs {
		p, err := a.mcpProject(id)
		if err != nil {
			return nil, err
		}
		if p.Kind == store.ProjectKindNightly {
			return nil, fmt.Errorf("%q is a nightly project: use start_stack", p.Name)
		}
		if !slices.ContainsFunc(projects, func(o Project) bool { return o.ID == id }) {
			projects = append(projects, p)
			status.Items = append(status.Items, mcpBatchItem{ProjectID: id, Name: p.Name, State: "waiting"})
		}
	}
	b := &a.mcp.batch
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancel != nil {
		return nil, errors.New("stack_projects is running already: see get_stacking_status")
	}
	if a.stacks.isRunning() {
		return nil, errStackingRunning
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel, b.status = cancel, status
	go a.runBatch(ctx, projects, dest)
	return map[string]any{"started": true, "projects": len(projects)}, nil
}

func (a *App) runBatch(ctx context.Context, projects []Project, dest string) {
	b := &a.mcp.batch
	defer func() {
		b.mu.Lock()
		b.cancel()
		b.cancel, b.status.Running = nil, false
		b.mu.Unlock()
		a.mcpChanged(eventProjects, eventLibrary)
	}()
	for i, p := range projects {
		if ctx.Err() != nil {
			b.set(i, "cancelled", "", nil)
			continue
		}
		b.set(i, "stacking", "", nil)
		saved, err := a.stackAndSave(ctx, p, dest)
		switch {
		case errors.Is(err, context.Canceled):
			b.set(i, "cancelled", "", nil)
			b.stop() // also when the user cancelled it in the app
		case err != nil:
			b.set(i, "failed", "", err)
		default:
			b.set(i, "saved", saved, nil)
		}
	}
}

// stackAndSave stacks a project with its own options and copies the stack to
// the library folder dest ("": its target's own), unless that was done already.
// It returns the copy.
func (a *App) stackAndSave(ctx context.Context, p Project, dest string) (string, error) {
	if saved, err := a.savedStack(p); err != nil || saved != "" {
		return saved, err
	}
	if dest == "" {
		var err error
		if dest, err = a.targetFolder(p); err != nil {
			return "", err
		}
	}
	opts, err := a.GetStackingOptions(p.Folder)
	if err != nil {
		return "", err
	}
	var end projectStackEnd
	for {
		var ended <-chan projectStackEnd
		if ended, err = a.startProjectStack(p.Folder, opts); err == nil {
			select {
			case end = <-ended:
			case <-ctx.Done():
				a.CancelStacking()
				end = <-ended
			}
			break
		}
		if !errors.Is(err, errStackingRunning) {
			return "", err
		}
		// The user started another one: after it.
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if end.err != nil {
		return "", end.err
	}
	if len(end.outputs) == 0 {
		return "", errors.New("it made no stack")
	}
	stack := end.outputs[0]
	res, err := a.ImportOutputFiles([]string{stack}, dest)
	if err == nil && len(res.Conflicts) > 0 { // another target with the same name
		dest = filepath.Join(dest, filepath.Base(p.Folder))
		if res, err = a.ImportOutputFiles([]string{stack}, dest); err == nil && len(res.Conflicts) > 0 {
			err = fmt.Errorf("%s is in %s already", filepath.Base(stack), dest)
		}
	}
	if err != nil {
		return "", fmt.Errorf("stacked, but not saved to the library: %w", err)
	}
	return filepath.Join(dest, filepath.Base(stack)), nil
}

var reFolderName = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]`)

// targetFolder is the library folder for a project's stack: named after its
// target and telescope, or after the project when its lights are of several.
func (a *App) targetFolder(p Project) (string, error) {
	root, err := a.mcpRoot()
	if err != nil {
		return "", err
	}
	entries, err := projectLights(p.Folder)
	if err != nil {
		return "", err
	}
	frames, err := a.store().GetFrames(entryPaths(entries))
	if err != nil {
		return "", err
	}
	names := map[string]bool{}
	for _, f := range frames {
		names[strings.TrimSpace(f.Object)+" "+scopeModel(f.Telescope)] = true
	}
	name := p.Name
	if len(names) == 1 {
		for n := range names {
			if strings.TrimSpace(n) != "" {
				name = n
			}
		}
	}
	name = strings.Trim(reFolderName.ReplaceAllString(name, "_"), ". ")
	if name == "" {
		name = filepath.Base(p.Folder)
	}
	return filepath.Join(root, name), nil
}

// savedStack is the library's copy of the latest stack of a project's lights,
// "" if there is none or lights were added or removed since.
func (a *App) savedStack(p Project) (string, error) {
	rows, err := a.store().ListSessionStacks(p.ID)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	row := rows[len(rows)-1]
	entries, err := projectLights(p.Folder)
	if err != nil || addedAfter(entries, row.CreatedAt) != "" || (!row.SubsDeleted && row.Subs != len(entries)) {
		return "", err
	}
	if _, err := os.Stat(row.StackPath); err != nil {
		return "", nil // gone: stack it again
	}
	return a.libraryCopy(row.StackPath)
}

// ---- Checking and deleting ----

// mcpMinStacked is the share of the subs a stack must hold, by default, for
// delete_stacked_subs to delete them: what the default frame filters leave, at
// the least, when every sub could be aligned.
const mcpMinStacked = 95

// mcpStackedSubs is a set of subs and the stack made of them: a night of a
// nightly project, or all lights of a standard one.
type mcpStackedSubs struct {
	Night      string  `json:"night,omitempty"`
	Subs       int     `json:"subs"`
	SizeGB     float64 `json:"sizeGB"`
	Stack      string  `json:"stack,omitempty"` // in the library
	StackCount int     `json:"stackCount"`
	Percent    float64 `json:"stackedPercent"`
	// Summary says how many were left out of the stack, and why.
	Summary string `json:"summary,omitempty"`
	// Area is the stack's size relative to one sub's.
	Area     float64  `json:"areaPercent,omitempty"`
	Warnings []string `json:"warnings,omitempty"`
	// Refused is why the subs can't go ("" if they can).
	Refused string `json:"refused,omitempty"`
	Deleted int    `json:"deleted,omitempty"`
	Error   string `json:"error,omitempty"`

	entries   []projectfs.Entry
	lightsDir string
	row       store.SessionStackRow
}

func (n mcpStackedSubs) refuse(format string, args ...any) mcpStackedSubs {
	n.Refused = fmt.Sprintf(format, args...)
	return n
}

type mcpCheckSubs struct {
	ProjectIDs []int64  `json:"projectIds" jsonschema:"20 at most"`
	MinStacked *float64 `json:"minStackedPercent,omitempty" jsonschema:"as in delete_stacked_subs"`
}

type mcpCheckedProject struct {
	ProjectID int64  `json:"projectId"`
	Name      string `json:"name"`
	// Deletable sums up what delete_stacked_subs would delete now:
	// expectedCount for the whole project.
	Deletable int              `json:"deletableSubs"`
	SizeGB    float64          `json:"deletableGB"`
	Stacks    []mcpStackedSubs `json:"stacks"`
}

func (a *App) mcpCheckStackedSubs(in mcpCheckSubs) (any, error) {
	if len(in.ProjectIDs) == 0 || len(in.ProjectIDs) > 20 {
		return nil, errors.New("name 1 to 20 projects")
	}
	uses, err := a.projectsByFrame()
	if err != nil {
		return nil, err
	}
	out := []mcpCheckedProject{}
	for _, id := range in.ProjectIDs {
		p, err := a.mcpProject(id)
		if err != nil {
			return nil, err
		}
		c := mcpCheckedProject{ProjectID: id, Name: p.Name}
		if c.Stacks, err = a.stackedSubs(p, nil, in.MinStacked, uses); err != nil {
			return nil, err
		}
		for _, n := range c.Stacks {
			if n.Refused == "" {
				c.Deletable += n.Subs
				c.SizeGB = math.Round((c.SizeGB+n.SizeGB)*100) / 100
			}
		}
		out = append(out, c)
	}
	return map[string]any{"projects": out}, nil
}

type mcpDeleteSubs struct {
	ProjectID  int64    `json:"projectId"`
	Nights     []string `json:"nights,omitempty" jsonschema:"nightly projects: keys of the nights (get_project)"`
	MinStacked *float64 `json:"minStackedPercent,omitempty" jsonschema:"refuse a stack that holds a smaller share of the subs: 95 by default, which is what the default frame filters leave when every sub was aligned"`
	DryRun     *bool    `json:"dryRun,omitempty" jsonschema:"true (default) only says what would be deleted; false deletes it"`
	Count      *int     `json:"expectedCount,omitempty" jsonschema:"required with dryRun false: how many subs the user agreed to delete; nothing is deleted if it differs"`
}

// mcpDeleteStackedSubs deletes subs already stacked, the way the stacking
// form's own option does, but after the stack could be looked at.
func (a *App) mcpDeleteStackedSubs(in mcpDeleteSubs) (any, error) {
	p, err := a.mcpProject(in.ProjectID)
	if err != nil {
		return nil, err
	}
	nightly := p.Kind == store.ProjectKindNightly
	if nightly && len(in.Nights) == 0 {
		return nil, errors.New("name the nights")
	}
	if !nightly && len(in.Nights) > 0 {
		return nil, errors.New("this isn't a nightly project: it has no nights")
	}
	if a.stacks.isRunning() || a.mcp.batch.isRunning() {
		return nil, errStackingRunning
	}
	uses, err := a.projectsByFrame()
	if err != nil {
		return nil, err
	}
	stacks, err := a.stackedSubs(p, in.Nights, in.MinStacked, uses)
	if err != nil {
		return nil, err
	}
	count := 0
	for _, n := range stacks {
		if n.Refused == "" {
			count += n.Subs
		}
	}
	dry := in.DryRun == nil || *in.DryRun
	if !dry && count > 0 {
		if in.Count == nil {
			return nil, fmt.Errorf("dryRun false needs expectedCount: %d subs would go now", count)
		}
		if *in.Count != count {
			return nil, fmt.Errorf("%d subs would go, not %d: nothing was deleted", count, *in.Count)
		}
	}
	deleted := 0
	for i := range stacks {
		n := &stacks[i]
		if n.Refused != "" || dry {
			continue
		}
		if n.Deleted, err = a.deleteStackedSubs(n.entries, n.lightsDir, n.Stack); err != nil {
			n.Error = err.Error()
		}
		if n.Deleted > 0 {
			_ = a.store().MarkSessionStackSubsDeleted(n.row.ID)
		}
		deleted += n.Deleted
	}
	return map[string]any{"dryRun": dry, "deletableSubs": count, "deletedSubs": deleted, "stacks": stacks}, nil
}

// stackedSubs checks the subs of a project, per stack: of the given nights,
// or all nights that have any when nights is empty.
func (a *App) stackedSubs(p Project, nights []string, minStacked *float64, uses map[string][]Project) ([]mcpStackedSubs, error) {
	least := float64(mcpMinStacked)
	if minStacked != nil {
		least = *minStacked
	}
	rows, err := a.store().ListSessionStacks(p.ID)
	if err != nil {
		return nil, err
	}
	latest := map[string]store.SessionStackRow{}
	for _, r := range rows {
		latest[r.SessionKey] = r // oldest first
	}
	if p.Kind != store.ProjectKindNightly {
		entries, err := projectLights(p.Folder)
		if err != nil {
			return nil, err
		}
		n := mcpStackedSubs{entries: entries, lightsDir: filepath.Join(p.Folder, projectfs.DirLights), row: latest[""]}
		n = a.checkStackedSubs(n, p.ID, least, uses)
		if n.Refused == "" { // a night's stack is in the library anyway
			n = a.checkSaved(n)
		}
		return []mcpStackedSubs{n}, nil
	}
	known, err := projectfs.ListSessions(p.Folder)
	if err != nil {
		return nil, err
	}
	all := len(nights) == 0
	if all {
		nights = known
	}
	out := []mcpStackedSubs{}
	done := map[string]bool{}
	for _, key := range nights {
		if done[key] {
			continue
		}
		done[key] = true
		n := mcpStackedSubs{Night: key}
		if !slices.Contains(known, key) {
			out = append(out, n.refuse("no such night in the project"))
			continue
		}
		if n.entries, err = projectfs.ListSessionFrames(p.Folder, key); err != nil {
			return nil, err
		}
		if all && len(n.entries) == 0 {
			continue
		}
		n.row, n.Stack = latest[key], latest[key].StackPath
		n.lightsDir = filepath.Join(projectfs.SessionDir(p.Folder, key), projectfs.DirLights)
		out = append(out, a.checkStackedSubs(n, p.ID, least, uses))
	}
	return out, nil
}

// checkSaved finds the stack's copy in the library: the project's own folder
// is a work folder.
func (a *App) checkSaved(n mcpStackedSubs) mcpStackedSubs {
	saved, err := a.libraryCopy(n.row.StackPath)
	if err != nil {
		return n.refuse("%v", err)
	}
	if saved == "" {
		return n.refuse("%s isn't in the library: save it first (save_project_outputs)", filepath.Base(n.row.StackPath))
	}
	n.Stack = saved
	return n
}

// checkStackedSubs checks whether subs may be deleted: their stack must be
// readable and hold at least least percent of them, nearly all must have been
// aligned, none may have been added since, and no other project may use them.
func (a *App) checkStackedSubs(n mcpStackedSubs, projectID int64, least float64, uses map[string][]Project) mcpStackedSubs {
	row := n.row
	frames, err := a.store().GetFrames(entryPaths(n.entries))
	if err != nil {
		return n.refuse("%v", err)
	}
	for _, f := range frames {
		n.SizeGB += float64(f.FileSize) / 1e9
	}
	n.SizeGB = math.Round(n.SizeGB*100) / 100
	n.Subs, n.Summary = len(n.entries), row.Summary
	switch {
	case n.Subs == 0:
		return n.refuse("it has no subs left")
	case row.StackPath == "":
		return n.refuse("it hasn't been stacked (Eirin before 2.11 didn't record it): stack it")
	case row.SubsDeleted:
		return n.refuse("its stacked subs were deleted already: the ones here came later")
	}
	info, err := stacking.ReadStackInfo(row.StackPath)
	if err != nil {
		return n.refuse("its stack can't be read: %v", err)
	}
	// The count in the file itself, not only the one on record. The record's is
	// lower when other stacks were merged in: those don't hold these subs.
	n.StackCount = min(info.StackCount, row.StackCount)
	subs := max(n.Subs, row.Subs)
	n.Percent = stackedPercent(n.StackCount, subs)
	if area := stackArea(row.StackPath, n.entries[0].SourcePath); area > 0 {
		n.Area = math.Round(100 * area)
		if n.Area < 95 {
			n.Warnings = append(n.Warnings, fmt.Sprintf("the stack covers only %.0f%% of the area of one sub: the rest is lost with the subs (stack with framing full to keep it)", n.Area))
		}
	}
	if name := usedElsewhere(n.entries, uses, projectID); name != "" {
		return n.refuse("the project %q uses some of them too", name)
	}
	if why := whyKeepSubs(n.StackCount, subs, row.Unregistered, least); why != "" {
		return n.refuse("%s", why)
	}
	// Subs added after stacking aren't in it, whatever the count says.
	if name := addedAfter(n.entries, row.CreatedAt); name != "" {
		return n.refuse("%s was added after it was stacked: stack it again", name)
	}
	return n
}

// stackArea is the number of pixels of a stack relative to one of its subs (0
// when either can't be read).
func stackArea(stack, sub string) float64 {
	s, err := fits.ReadFITSHeader(stack)
	if err != nil {
		return 0
	}
	f, err := fits.ReadFITSHeader(sub)
	if err != nil || f.Width*f.Height == 0 {
		return 0
	}
	return float64(s.Width*s.Height) / float64(f.Width*f.Height)
}

func (a *App) addOldSubsTools(r *mcpserver.Registry) {
	projects := []string{eventProjects, eventLibrary}
	r.Prompts = append(r.Prompts, mcpserver.Prompt{
		Name: "clear_old_subs", Title: "Clear old subs",
		Description: "Stack the old subs of each target, check the stacks, and delete the subs once you confirm.",
		Text:        clearOldSubsGuide,
	})
	mcpTool(r, "clear_old_subs_guide", "How to clear old subs",
		"The procedure for clearing old subs off the disk. Read it before anything else when the user wants to free space, or to replace old subs with stacks.",
		func(context.Context, struct{}) (any, error) { return map[string]any{"guide": clearOldSubsGuide}, nil })
	mcpTool(r, "find_old_subs", "Find old subs",
		"The light frames up to a night, per target (folder, object, telescope and filter), biggest on disk first: what could be stacked once and then deleted to free space. Also says which projects already use them, and whether they point at different places (mosaic). Rejected and damaged subs aren't among the frames.",
		func(_ context.Context, in mcpOldSubs) (any, error) { return a.mcpFindOldSubs(in) })
	mcpTool(r, "check_stacked_subs", "Check stacked subs",
		"Per project (and night), how good a replacement the stack is for its subs, and whether delete_stacked_subs would delete them now or why it refuses. Changes nothing.",
		func(_ context.Context, in mcpCheckSubs) (any, error) { return a.mcpCheckStackedSubs(in) })
	mcpChange(a, r, mcpserver.AccessWrite, projects, "create_old_subs_projects", "Create projects of old subs",
		"Create a standard project per target of find_old_subs, with exactly its old subs, or two when it was shot both in EQ and in alt-az mode. They are set up for a stack without empty corners and with nothing applied (of a mosaic, everything is kept). Next, reject what the frame check finds, then stack_projects: see clear_old_subs_guide.",
		func(_ context.Context, in mcpOldSubsProjects) (any, error) { return a.mcpCreateOldSubsProjects(in) })
	mcpChange(a, r, mcpserver.AccessWrite, projects, "stack_projects", "Stack several projects",
		"Stack standard projects one after another in the background, each with its own options as last used, and copy each stack to the library, by default to its target's own folder. One that fails doesn't stop the others. Follow it with get_stacking_status.",
		func(_ context.Context, in mcpStackProjects) (any, error) { return a.mcpStackProjects(in) })
	mcpChange(a, r, mcpserver.AccessDelete, projects, "delete_stacked_subs", "Delete stacked subs",
		"Delete from the library, for good, subs that are already stacked, and never import them again: of a nightly project, those of the nights you name; of a standard project, all its lights, once its latest stack was saved to the library. Refuses for the reasons check_stacked_subs gives. By default a dry run: look at the stack (view_picture), show the user what would go, and only then repeat it with dryRun false and expectedCount.",
		func(_ context.Context, in mcpDeleteSubs) (any, error) { return a.mcpDeleteStackedSubs(in) })
}
